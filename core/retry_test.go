package core_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/v221"
	"github.com/stretchr/testify/require"
)

func retryClient() *core.Client {
	return core.NewClient(core.WithRetry(2), core.WithRetryBackoff(time.Millisecond))
}

// countingServer replies with the given statuses in order (last one repeats).
func countingServer(t *testing.T, statuses ...int) (*httptest.Server, *int32) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(atomic.AddInt32(&n, 1)) - 1
		if i >= len(statuses) {
			i = len(statuses) - 1
		}
		w.WriteHeader(statuses[i])
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func TestRetryPostServerErrorNotRetried(t *testing.T) {
	srv, n := countingServer(t, 502, 200)
	resp, err := retryClient().Do(context.Background(), http.MethodPost, srv.URL, map[string]string{"a": "b"})
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, 502, resp.StatusCode)
	require.EqualValues(t, 1, atomic.LoadInt32(n))
}

func TestRetryPostConnectionDroppedNotRetried(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		conn, _, err := w.(http.Hijacker).Hijack()
		require.NoError(t, err)
		_ = conn.Close()
	}))
	defer srv.Close()
	resp, err := retryClient().Do(context.Background(), http.MethodPost, srv.URL, nil)
	require.Error(t, err)
	require.Nil(t, resp)
	require.EqualValues(t, 1, atomic.LoadInt32(&n))
}

func TestRetryPostTooManyRequestsRetried(t *testing.T) {
	srv, n := countingServer(t, 429, 200)
	resp, err := retryClient().Do(context.Background(), http.MethodPost, srv.URL, nil)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, 200, resp.StatusCode)
	require.EqualValues(t, 2, atomic.LoadInt32(n))
}

type countingDoer struct {
	n    int32
	next func(*http.Request) (*http.Response, error)
}

func (d *countingDoer) Do(req *http.Request) (*http.Response, error) {
	atomic.AddInt32(&d.n, 1)
	return d.next(req)
}

func TestRetryPostDialErrorRetried(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	url := "http://" + l.Addr().String()
	require.NoError(t, l.Close()) // port now refuses connections

	d := &countingDoer{next: http.DefaultClient.Do}
	c := core.NewClient(core.WithHTTPClient(d), core.WithRetry(2), core.WithRetryBackoff(time.Millisecond))
	_, err = c.Do(context.Background(), http.MethodPost, url, nil)
	require.Error(t, err)
	require.EqualValues(t, 3, atomic.LoadInt32(&d.n))
}

func TestRetryIdempotentMethodsRetried(t *testing.T) {
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete, "get"} {
		srv, n := countingServer(t, 502, 200)
		resp, err := retryClient().Do(context.Background(), m, srv.URL, nil)
		require.NoError(t, err, m)
		_ = resp.Body.Close()
		require.Equal(t, 200, resp.StatusCode, m)
		require.EqualValues(t, 2, atomic.LoadInt32(n), m)
	}
}

func TestRetryPatchNotRetried(t *testing.T) {
	srv, n := countingServer(t, 503, 200)
	resp, err := retryClient().Do(context.Background(), http.MethodPatch, srv.URL, nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, 503, resp.StatusCode)
	require.EqualValues(t, 1, atomic.LoadInt32(n))
}

// keyServer replies with the given statuses in order (last repeats) and records
// the Idempotency-Key header of every request.
func keyServer(t *testing.T, statuses ...int) (*httptest.Server, func() []string) {
	var mu sync.Mutex
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		i := len(keys)
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		mu.Unlock()
		if i >= len(statuses) {
			i = len(statuses) - 1
		}
		w.WriteHeader(statuses[i])
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), keys...)
	}
}

func TestRetryPostWithIdempotencyKeyRetried(t *testing.T) {
	srv, keys := keyServer(t, 502, 502, 200)
	ctx := core.ContextWithIdempotencyKey(context.Background(), "op-1")
	resp, err := retryClient().Do(ctx, http.MethodPost, srv.URL, nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	require.Equal(t, []string{"op-1", "op-1", "op-1"}, keys())
}

func TestRetryPostWithoutKeySendsNoHeader(t *testing.T) {
	srv, keys := keyServer(t, 502, 200)
	resp, err := retryClient().Do(context.Background(), http.MethodPost, srv.URL, nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, 502, resp.StatusCode)
	require.Equal(t, []string{""}, keys())
}

func TestRetryEmptyIdempotencyKeyIsNoKey(t *testing.T) {
	for _, k := range []string{"", "  \t"} {
		srv, keys := keyServer(t, 502, 200)
		ctx := core.ContextWithIdempotencyKey(context.Background(), k)
		resp, err := retryClient().Do(ctx, http.MethodPost, srv.URL, nil)
		require.NoError(t, err)
		_ = resp.Body.Close()
		require.Equal(t, 502, resp.StatusCode)
		require.Equal(t, []string{""}, keys())
	}
}

func TestRetryPatchWithIdempotencyKeyRetried(t *testing.T) {
	srv, keys := keyServer(t, 503, 200)
	ctx := core.ContextWithIdempotencyKey(context.Background(), "op-2")
	resp, err := retryClient().Do(ctx, http.MethodPatch, srv.URL, nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	require.Equal(t, []string{"op-2", "op-2"}, keys())
}

func TestRetryStopsOnCancelledContext(t *testing.T) {
	srv, n := countingServer(t, 502)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := retryClient().Do(ctx, http.MethodGet, srv.URL, nil)
	require.Error(t, err)
	require.EqualValues(t, 0, atomic.LoadInt32(n))
}

func TestRetryGeneratedClientStartSessionSentOnce(t *testing.T) {
	srv, n := countingServer(t, 502, 200)
	rc := v221.NewCommandsReceiverClient(retryClient(), srv.URL)
	_, err := rc.PostStartSession(context.Background(), v221.StartSession{ResponseURL: "https://x/y", LocationID: "L1"})
	require.Error(t, err)
	require.EqualValues(t, 1, atomic.LoadInt32(n))
}

func TestRetryGeneratedClientStartSessionWithKeyRetried(t *testing.T) {
	srv, keys := keyServer(t, 502, 200)
	rc := v221.NewCommandsReceiverClient(retryClient(), srv.URL)
	ctx := core.ContextWithIdempotencyKey(context.Background(), "start-1")
	_, err := rc.PostStartSession(ctx, v221.StartSession{ResponseURL: "https://x/y", LocationID: "L1"})
	require.NoError(t, err)
	require.Equal(t, []string{"start-1", "start-1"}, keys())
}

func TestRetryAfterSecondsRespected(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	start := time.Now()
	resp, err := retryClient().Do(context.Background(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, 200, resp.StatusCode)
	require.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond)
	require.EqualValues(t, 2, atomic.LoadInt32(&n))
}

func TestRetryAfterHTTPDateRespected(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) == 1 {
			w.Header().Set("Retry-After", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	start := time.Now()
	resp, err := retryClient().Do(context.Background(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, 200, resp.StatusCode)
	// HTTP-date has one-second resolution, so the wait is between ~1s and 2s.
	require.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond)
}

func TestRetryAfterCancelDuringWait(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := retryClient().Do(ctx, http.MethodGet, srv.URL, nil)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(start), 5*time.Second)
	require.EqualValues(t, 1, atomic.LoadInt32(&n))
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	resp := func(code int, v string) *http.Response {
		h := http.Header{}
		if v != "" {
			h.Set("Retry-After", v)
		}
		return &http.Response{StatusCode: code, Header: h}
	}
	cases := []struct {
		name string
		resp *http.Response
		want time.Duration
		ok   bool
	}{
		{"seconds", resp(429, "5"), 5 * time.Second, true},
		{"seconds 503", resp(503, " 7 "), 7 * time.Second, true},
		{"capped seconds", resp(429, "3600"), core.MaxRetryAfter, true},
		{"huge seconds", resp(429, "99999999999999999999"), 0, false},
		{"date", resp(503, now.Add(10*time.Second).Format(http.TimeFormat)), 10 * time.Second, true},
		{"capped date", resp(503, now.Add(time.Hour).Format(http.TimeFormat)), core.MaxRetryAfter, true},
		{"past date", resp(503, now.Add(-time.Minute).Format(http.TimeFormat)), 0, false},
		{"negative", resp(429, "-1"), 0, false},
		{"garbage", resp(429, "soon"), 0, false},
		{"missing", resp(429, ""), 0, false},
		{"ignored on 500", resp(500, "5"), 0, false},
	}
	for _, tc := range cases {
		d, ok := core.ParseRetryAfter(tc.resp, now)
		require.Equal(t, tc.ok, ok, tc.name)
		require.Equal(t, tc.want, d, tc.name)
	}
}

func TestRetryNXDOMAINNotRetried(t *testing.T) {
	nx := &net.DNSError{Err: "no such host", Name: "nope.invalid", IsNotFound: true}
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		d := &countingDoer{next: func(*http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("Get: %w", &url.Error{Op: "Get", URL: "http://nope.invalid", Err: nx})
		}}
		c := core.NewClient(core.WithHTTPClient(d), core.WithRetry(2), core.WithRetryBackoff(time.Millisecond))
		_, err := c.Do(context.Background(), m, "http://nope.invalid", nil)
		require.Error(t, err, m)
		require.EqualValues(t, 1, atomic.LoadInt32(&d.n), m)
	}
}

func TestRetryOtherDNSErrorRetriedForPost(t *testing.T) {
	d := &countingDoer{next: func(*http.Request) (*http.Response, error) {
		return nil, &net.DNSError{Err: "server misbehaving", Name: "x", IsTemporary: true}
	}}
	c := core.NewClient(core.WithHTTPClient(d), core.WithRetry(2), core.WithRetryBackoff(time.Millisecond))
	_, err := c.Do(context.Background(), http.MethodPost, "http://x", nil)
	require.Error(t, err)
	require.EqualValues(t, 3, atomic.LoadInt32(&d.n))
}

func TestRetryRequestTimeoutOnlyForIdempotent(t *testing.T) {
	srv, n := countingServer(t, 408, 200)
	resp, err := retryClient().Do(context.Background(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, 200, resp.StatusCode)
	require.EqualValues(t, 2, atomic.LoadInt32(n))

	srv, n = countingServer(t, 408, 200)
	resp2, err := retryClient().Do(context.Background(), http.MethodPost, srv.URL, nil)
	require.NoError(t, err)
	defer func() { _ = resp2.Body.Close() }()
	require.Equal(t, 408, resp2.StatusCode)
	require.EqualValues(t, 1, atomic.LoadInt32(n))
}
