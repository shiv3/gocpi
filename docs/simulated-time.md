# Running at simulated / accelerated time

gocpi never reads the wall clock to decide what a price, a tariff window or a
token means. The few places that do read it are listed here, together with the
option that replaces them, so a test (or a simulator) can fast-forward time.

## What follows your clock

| Area | How time enters | What to do |
| --- | --- | --- |
| Response envelope `timestamp` (every generated handler, `core.WriteResponse`, `core.WriteError`, auth and panic errors) | `core.Server` clock | `core.NewServer(core.WithClock(clk.Now))` |
| Client `Retry-After` given as an HTTP-date (compared with "now") | `core.Client` clock | `core.WithClientClock(clk.Now)` |
| Client waits between retries (exponential backoff, `Retry-After`) | `core.Client` sleep | `core.WithClientSleep(func(ctx, d) error { clk.Advance(d); return ctx.Err() })` |
| Pricing: `CalculateCDR`, `CalculateWithTariff`, `VerifyCDR`, `VerifyWithTariff`, `pricing.Calculate`/`Verify` | Input only | Nothing to inject: the engine is a pure function of the CDR start/end, the charging periods and the tariffs. Tariff `start_time`/`end_time`, `day_of_week`, `start_date`/`end_date` restrictions are evaluated against the period timestamps in the CDR, in the time zone from `pricing.Options`/the location. |
| Pagination `date_from` / `date_to` | Query values | Plain filters supplied by the caller; no "now" involved. |
| `last_updated`, session/CDR timestamps, token validity (`valid_until`-style fields) | Your application | gocpi does not stamp or expire anything: your handlers set `last_updated` and decide validity. Use your own clock there. |

The `WithClock` function must be safe for concurrent use. It returns the time
that is written (converted to UTC) into the `timestamp` field.

```go
clk := newFakeClock(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
srv := core.NewServer(core.WithClock(clk.Now))
client := core.NewClient(
    core.WithRetry(3),
    core.WithClientClock(clk.Now),
    core.WithClientSleep(clk.Sleep), // advances the clock instead of blocking
)
```

## What stays on wall time

- Request latency metrics (`ObserveServer`, `ObserveClient`) measure real
  elapsed time with `time.Now`/`time.Since`. They are performance data, not
  protocol time.
- Without `WithClientSleep`, retry waits block on a real timer, and the
  `context` deadlines you pass to calls are the standard library's (wall time).
  A context deadline does not follow a fake clock; fast-forward by replacing the
  sleeper and not passing wall-clock deadlines in accelerated runs.
- The HTTP transport (`transport.Doer`) has its own timeouts. The default is
  `http.DefaultClient`, which has none; pass `core.WithHTTPClient` for your own.
- OCPI command timeouts (`START_SESSION` results arriving within a deadline,
  the 30 s the spec recommends) are not enforced by gocpi: the Sender/Receiver
  logic that waits for the `CommandResult` callback is the application's.
- `examples/` read `time.Now()` for demo data.

## Known limits

- A `WithClientSleep` function replaces both the backoff and the `Retry-After`
  wait; there is no separate hook for each.
- Retry backoff durations carry random jitter (0.5x to 1.5x), so tests should
  assert on the sleeper being called, not on exact backoff values (a
  `Retry-After` wait is exact).
- A custom `core.TokenStore` decides token validity; gocpi only asks it to look
  a token up.
