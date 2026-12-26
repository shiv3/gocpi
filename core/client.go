package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shiv3/gocpi/core/observability"
	"github.com/shiv3/gocpi/core/transport"
)

// Client is the base OCPI HTTP client. Generated module clients call into it; it
// injects auth, request-ID and tracing headers, optionally retries transient
// failures, records metrics, and exposes the raw response for the generic Decode
// helper.
//
// Retries are only attempted when they are safe. Idempotent methods (GET, HEAD,
// OPTIONS, PUT, DELETE) are retried on transport errors and on 408, 429, 500,
// 502, 503 and 504. Any other method (POST, PATCH, ...) is retried only when the
// peer certainly did not process the request: on a 429 response or on a failure
// to establish the connection (dial errors, DNS errors other than "no such
// host"). A POST that failed after it may have been sent (408, 5xx, reset,
// timeout) is never repeated automatically, because the peer may already have
// acted on it (e.g. a START_SESSION command). Following the net/http convention
// (a request with an Idempotency-Key header is replayable even for POST), a call
// whose context carries ContextWithIdempotencyKey is treated as idempotent and
// retried like GET or PUT, with the key sent as the Idempotency-Key header on
// every attempt. The decision is made on the request gocpi builds; headers
// added later by a custom transport.Doer are not considered. A DNS "no such
// host" (NXDOMAIN) error is never retried for any method, since retrying cannot
// help. When a 429 or 503 response carries a Retry-After header (delta-seconds
// or HTTP-date), it replaces the exponential backoff for that wait, capped at
// 30 seconds.
type Client struct {
	doer       transport.Doer
	token      string
	logger     *slog.Logger
	metrics    observability.Metrics
	maxRetries int
	retryBase  time.Duration
	now        func() time.Time
	sleepFn    func(ctx context.Context, d time.Duration) error
}

// ClientOption configures a Client.
type ClientOption func(*Client)

// NewClient returns a new Client configured by opts. Unset options fall back to
// http.DefaultClient, slog.Default(), no-op metrics and no retries.
func NewClient(opts ...ClientOption) *Client {
	c := &Client{retryBase: 200 * time.Millisecond}
	for _, opt := range opts {
		opt(c)
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.sleepFn == nil {
		c.sleepFn = sleep
	}
	if c.doer == nil {
		c.doer = http.DefaultClient
	}
	if c.logger == nil {
		c.logger = slog.Default()
	}
	if c.metrics == nil {
		c.metrics = observability.NoopMetrics{}
	}
	return c
}

// Do performs an OCPI HTTP request to rawURL, injecting the Authorization (Token)
// header and X-Request-ID/X-Correlation-ID. body, when non-nil, is JSON-encoded.
// Transient failures are retried up to the configured number of attempts
// (WithRetry) with exponential backoff, subject to the method rule: idempotent
// methods (GET, HEAD, OPTIONS, PUT, DELETE) are retried on transport errors and
// 408/429/500/502/503/504; other methods (POST, PATCH, ...) are retried only on
// 429 or when the connection could not be established (dial error or a DNS
// error other than "no such host"), since anything else may mean the peer
// already processed the request. A DNS "no such host" error is never retried.
// A Retry-After header on a retried 429 or 503 response (delta-seconds or
// HTTP-date) is used instead of the backoff, capped at 30 seconds. When a
// failure is not retried, the response (for a status) or the error (for a
// transport failure) is returned as-is. A context carrying
// ContextWithIdempotencyKey makes the call idempotent whatever its method: the
// key is sent as the Idempotency-Key header on every attempt and the call is
// retried like GET or PUT (the net/http convention for replayable requests).
// OCPI defines no idempotency mechanism, so the key asserts that a repeat is
// safe or will be deduplicated by the peer. Retries and waits stop as soon as ctx is done. The
// caller decodes the response via Decode[T].
func (c *Client) Do(ctx context.Context, method, rawURL string, body any) (*http.Response, error) {
	var bodyBytes []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("core: marshal request body: %w", err)
		}
		bodyBytes = b
	}

	attempts := c.maxRetries + 1
	idemKey := idempotencyKeyFromContext(ctx)
	replay := replayable(method, idemKey != "")
	var lastErr error
	var serverWait time.Duration // from Retry-After; 0 means use backoff
	for i := 0; i < attempts; i++ {
		if i > 0 {
			wait := backoff(i, c.retryBase)
			if serverWait > 0 {
				wait = serverWait
			}
			serverWait = 0
			if err := c.sleepFn(ctx, wait); err != nil {
				return nil, err
			}
		}

		var reader io.Reader
		if bodyBytes != nil {
			reader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
		if err != nil {
			return nil, fmt.Errorf("core: build request: %w", err)
		}
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Token "+EncodeToken(c.token))
		}
		reqID := RequestIDFromContext(ctx)
		if reqID == "" {
			reqID = NewRequestID()
		}
		if idemKey != "" {
			req.Header.Set("Idempotency-Key", idemKey)
		}
		req.Header.Set("X-Request-ID", reqID)
		req.Header.Set("X-Correlation-ID", reqID)

		start := time.Now()
		resp, err := c.doer.Do(req)
		if err != nil {
			lastErr = err
			retryable := !dnsNotFound(err) && (replay || neverSent(err))
			if ctx.Err() != nil || !retryable {
				return nil, err
			}
			continue
		}
		c.metrics.ObserveClient(method, resp.StatusCode, time.Since(start))
		if i < attempts-1 && retryableStatus(resp.StatusCode) &&
			(replay || resp.StatusCode == http.StatusTooManyRequests) {
			if d, ok := retryAfter(resp, c.now()); ok {
				serverWait = d
			}
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("core: retryable status %d", resp.StatusCode)
			continue
		}
		return resp, nil
	}
	return nil, lastErr
}

// replayable reports whether a request may be repeated after it might have been
// processed: its method is idempotent or it carries an idempotency key (the same
// rule as net/http's Request.isReplayable).
func replayable(method string, hasKey bool) bool {
	return hasKey || idempotentMethod(method)
}

// idempotentMethod reports whether method is safe to repeat (RFC 9110 9.2.2).
func idempotentMethod(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

// neverSent reports whether err proves the request was never sent: the
// connection could not be established (dial or DNS failure). TLS handshake
// failures and timeouts after connect are deliberately not included.
func neverSent(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// dnsNotFound reports whether err is a DNS "no such host" (NXDOMAIN) failure.
// Retrying cannot help, so it is never retried, whatever the method.
func dnsNotFound(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && dnsErr.IsNotFound
}

// maxRetryAfter caps how long a Retry-After header can make the client wait, so
// a misbehaving or hostile peer cannot stall a call for hours.
const maxRetryAfter = 30 * time.Second

// retryAfter parses the Retry-After header of a 429 or 503 response, either
// delta-seconds or an HTTP-date (relative to now). The result is capped at
// maxRetryAfter. ok is false for other statuses, missing, negative, past or
// unparsable values, in which case the normal backoff applies.
func retryAfter(resp *http.Response, now time.Time) (d time.Duration, ok bool) {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
		return 0, false
	}
	v := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs < 0 {
			return 0, false
		}
		if secs >= int64(maxRetryAfter/time.Second) {
			return maxRetryAfter, true
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d <= 0 {
			return 0, false
		}
		return min(d, maxRetryAfter), true
	}
	return 0, false
}

func retryableStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

func backoff(attempt int, base time.Duration) time.Duration {
	d := float64(base) * math.Pow(2, float64(attempt-1))
	return time.Duration(d * (0.5 + rand.Float64())) // 0.5x..1.5x jitter
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// WithClientClock sets the clock used to interpret an HTTP-date Retry-After
// header (the date is compared with this clock's now). The default is
// time.Now. Request latency metrics keep measuring wall time. A nil now keeps
// the default.
func WithClientClock(now func() time.Time) ClientOption {
	return func(c *Client) {
		if now != nil {
			c.now = now
		}
	}
}

// WithClientSleep replaces how the client waits between retries (backoff and
// Retry-After). The function must return ctx.Err() when ctx is done before d
// has elapsed. The default waits on a wall-clock timer. Use it with a
// simulated clock so that retries advance simulated time instead of blocking.
// A nil fn keeps the default.
func WithClientSleep(fn func(ctx context.Context, d time.Duration) error) ClientOption {
	return func(c *Client) {
		if fn != nil {
			c.sleepFn = fn
		}
	}
}

// WithHTTPClient sets the underlying HTTP transport.
func WithHTTPClient(d transport.Doer) ClientOption { return func(c *Client) { c.doer = d } }

// WithToken sets the outbound credentials token (already decoded; the client
// Base64-encodes it for the Authorization header).
func WithToken(token string) ClientOption { return func(c *Client) { c.token = token } }

// WithClientLogger sets the client logger.
func WithClientLogger(l *slog.Logger) ClientOption { return func(c *Client) { c.logger = l } }

// WithClientMetrics sets the client metrics sink.
func WithClientMetrics(m observability.Metrics) ClientOption {
	return func(c *Client) { c.metrics = m }
}

// WithRetry sets how many times a transient failure is retried (0 = no retry).
// Idempotent requests are retried on transport errors and 408/429/500/502/503/504.
// Non-idempotent requests (POST, PATCH, ...) are retried only when they were
// certainly not processed (429 or a dial/DNS failure), unless the call's context
// carries ContextWithIdempotencyKey, which makes it idempotent (net/http treats
// a request with an Idempotency-Key header as replayable). A DNS "no such host"
// error is never retried. Retry-After on 429/503 replaces the backoff (capped at
// 30 seconds). See Client.Do and ContextWithIdempotencyKey.
func WithRetry(maxRetries int) ClientOption { return func(c *Client) { c.maxRetries = maxRetries } }

// WithRetryBackoff sets the base delay for exponential backoff between retries.
func WithRetryBackoff(base time.Duration) ClientOption {
	return func(c *Client) { c.retryBase = base }
}
