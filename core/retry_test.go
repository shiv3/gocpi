package core_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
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

func TestRetryPostUnsafeOptIn(t *testing.T) {
	srv, n := countingServer(t, 502, 200)
	ctx := core.ContextWithUnsafeRetry(context.Background())
	resp, err := retryClient().Do(ctx, http.MethodPost, srv.URL, nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	require.EqualValues(t, 2, atomic.LoadInt32(n))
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
