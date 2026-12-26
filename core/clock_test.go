package core_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/stretchr/testify/require"
)

// fakeClock is a manually advanced clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func envelopeTimestamp(t *testing.T, h http.Handler, path string) time.Time {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var env struct {
		Timestamp time.Time `json:"timestamp"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
	return env.Timestamp
}

func TestServerClockStampsEnvelope(t *testing.T) {
	clk := &fakeClock{t: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)}
	srv := core.NewServer(core.WithClock(clk.Now))
	srv.Mux().Handle(http.MethodGet, "/ok", func(w http.ResponseWriter, r *http.Request) {
		_ = core.WriteResponse(w, http.StatusOK, struct{}{}, status.Success, "")
	})
	srv.Mux().Handle(http.MethodGet, "/err", func(w http.ResponseWriter, r *http.Request) {
		_ = core.WriteError(w, status.GenericClient("nope"))
	})
	srv.Mux().Handle(http.MethodGet, "/panic", func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})
	h := srv.Handler()

	for _, path := range []string{"/ok", "/err", "/panic"} {
		require.Equal(t, clk.Now(), envelopeTimestamp(t, h, path), path)
	}
	clk.Advance(48 * time.Hour)
	require.Equal(t, time.Date(2031, 3, 6, 5, 6, 7, 0, time.UTC), envelopeTimestamp(t, h, "/ok"))
}

type denyAll struct{}

func (denyAll) Lookup(context.Context, string) (core.Party, bool, error) {
	return core.Party{}, false, nil
}

func TestServerClockStampsAuthErrors(t *testing.T) {
	clk := &fakeClock{t: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)}
	srv := core.NewServer(core.WithClock(clk.Now), core.WithTokenStore(denyAll{}))
	require.Equal(t, clk.Now(), envelopeTimestamp(t, srv.Handler(), "/anything"))
}

func TestServerWithoutClockUsesWallTime(t *testing.T) {
	srv := core.NewServer()
	srv.Mux().Handle(http.MethodGet, "/ok", func(w http.ResponseWriter, r *http.Request) {
		_ = core.WriteResponse(w, http.StatusOK, struct{}{}, status.Success, "")
	})
	before := time.Now().Add(-time.Second)
	ts := envelopeTimestamp(t, srv.Handler(), "/ok")
	require.WithinDuration(t, time.Now(), ts, 5*time.Second)
	require.True(t, ts.After(before))
}

func TestClientClockAndSleepFastForward(t *testing.T) {
	clk := &fakeClock{t: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)}
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			// 20 s after the simulated now: far in the past of wall time.
			w.Header().Set("Retry-After", clk.Now().Add(20*time.Second).UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var waits []time.Duration
	c := core.NewClient(core.WithRetry(2), core.WithClientClock(clk.Now),
		core.WithClientSleep(func(ctx context.Context, d time.Duration) error {
			waits = append(waits, d)
			clk.Advance(d)
			return ctx.Err()
		}))
	start := time.Now()
	resp, err := c.Do(context.Background(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, 200, resp.StatusCode)
	require.Equal(t, []time.Duration{20 * time.Second}, waits)
	require.Less(t, time.Since(start), 5*time.Second, "must not block on wall time")
}
