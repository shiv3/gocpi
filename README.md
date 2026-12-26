# gocpi

[![Go Reference](https://pkg.go.dev/badge/github.com/shiv3/gocpi.svg)](https://pkg.go.dev/github.com/shiv3/gocpi)
[![CI](https://github.com/shiv3/gocpi/actions/workflows/ci.yml/badge.svg)](https://github.com/shiv3/gocpi/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

A generics-first **OCPI** (Open Charge Point Interface) implementation in Go for
**OCPI 2.1.1, 2.2.1 and 2.3.0** — the HTTP/JSON REST protocol for e-mobility
roaming between CPOs, eMSPs and Hubs.

> Status: WIP, pre-v1. Implemented: the `core` transport (envelope, status codes,
> pagination, token auth, routing, retries, metrics), generated types + typed
> clients + server handler interfaces for every module of all supported versions, role
> presets, the Versions/Credentials handshake, and two-layer validation
> (struct-tag + JSON-Schema). The public API may change before v1.0.

gocpi is the OCPI sibling of [gocpp](https://github.com/shiv3/gocpp) (OCPP) and
shares its philosophy: generics-first ergonomics, version-prefixed packages,
codegen from vendored OpenAPI specs, pluggable observability, and heavy testing.

## Why gocpi

- **Client + server in one module.** OCPI parties are both at once: gocpi gives
  you typed HTTP clients to call peers and `http.Handler` server endpoints to
  host your own — for every role (CPO, eMSP, Hub, ...).
- **Generated from vendored OpenAPI specs.** Types, clients and server handler
  interfaces for every module of OCPI 2.1.1 (`v211`), 2.2.1 (`v221`) and 2.3.0
  (`v230`, incl. bookings & payments) are generated from vendored OpenAPI specs.
  The 2.2.1/2.3.0 specs come from the
  [official OCPI OpenAPI specification](https://github.com/ocpi/openapi-specification);
  the 2.1.1 spec is community-derived and non-official.
- **OCPI semantics built in.** The standard response envelope, OCPI status codes,
  pagination (`Link` / `X-Total-Count` / `X-Limit` + iterators), Base64 token
  auth, the Versions+Credentials handshake, hub message-routing headers, and
  transient-failure retries.
- **Two-layer validation.** Generated `validate` struct tags (`core.Validate`)
  plus embedded JSON-Schema validators (`v211.ValidateJSON`, `v221.ValidateJSON`,
  `v230.ValidateJSON`).
- **Framework-agnostic.** The server is a plain `http.Handler` — mount it under
  any prefix in net/http, chi, echo, etc.
- **Pluggable observability.** `slog` logging and a `Metrics` interface with
  Prometheus and OpenTelemetry adapters.

## Pricing

The [`github.com/shiv3/gocpi/core/pricing`](https://github.com/shiv3/gocpi/tree/main/core/pricing)
package provides a version-neutral OCPI 2.2.1 and 2.3.0 tariff calculation and
CDR total verification engine. Version entry points live in the version
packages (`v221`, `v230`) and return the neutral `pricing.Report` / `pricing.Verdict`.

```go
import (
    pricing "github.com/shiv3/gocpi/core/pricing"
    "github.com/shiv3/gocpi/v221"
)

// Primary path: price using the tariffs embedded in the CDR (resolves each
// charging period's tariff_id, including multi-tariff CDRs).
rep, err := v221.CalculateCDR(cdr, pricing.Options{})
verdict, err := v221.VerifyCDR(cdr, pricing.Options{})

// Override path: price every period against an explicit tariff, ignoring
// per-period tariff_id.
rep, err = v221.CalculateWithTariff(cdr, tariff, pricing.Options{})
```

`CalculateCDR`/`VerifyCDR` resolve each charging period to its `tariff_id` from
the CDR's embedded `tariffs`, including CDRs that switch tariffs across periods.
The `step_size` ledger stays session-wide across tariff switches (the last priced
period's component supplies the step and prices the rounding delta). Periods with
no applicable tariff are excluded from cost but still advance the cumulative
restriction snapshots and the `Verify` volume audit.

Multi-tariff behaviors:

- `step_size` is applied once per session; mixed step values across tariffs emit
  `WarnMixedStepSize`.
- Each tariff's `FLAT` element is charged once.
- `min_price`/`max_price` are not applied when more than one tariff prices the
  session; the engine emits `WarnMinMaxUndefinedMultiTariff` and `Verify` reports
  `total_cost` as `NotVerifiable`.
- A period with a nil/unmatched `tariff_id` is zero-cost with `WarnPeriodNoTariff`
  (multiple tariffs) or rejected as `InvalidInput` (single tariff / unknown id).

Current v1 limitations:

- Reservation cost is not computed; its sub-total verifies as `NotVerifiable`.
- OCPI 2.3.0 booking-restricted elements are unsupported and never match.
- The local-time boundary-crossing diagnostic is deferred.
- Multi-timezone countries are not inferred; pass `Options.TimeZone`.
- Totals stay at OCPI scale-4 unless `Options.CurrencyPrecision` is set.

## Install

```sh
go get github.com/shiv3/gocpi
```

Requires Go 1.26+.

## Quick start

### CPO server

```go
cpo := core.NewServer(core.WithBaseURL("https://cpo.example/ocpi"))

// Versions + Credentials handshake endpoints.
// OnGet/OnUpdate/OnDelete are optional (nil => 405). A callback may return a
// *status.Error to choose the OCPI code/HTTP status; other errors become a
// generic 3000 and are only logged.
handshake.Mount(cpo.Mux(), handshake.ServerConfig{ /* versions, details, OnRegister, OnGet, OnUpdate, OnDelete */ })

// Functional-module endpoints for the CPO role (Locations Sender, Tokens
// Receiver, ...). A nil handler field is skipped.
v221.RegisterCPO(cpo.Mux(), "https://cpo.example/ocpi/2.2.1", v221.CPOHandlers{
    Locations: myLocationsSender, // implements v221.LocationsSenderHandler
})

http.ListenAndServe(":8080", cpo.Handler())
```

#### Party/path ownership check

With `core.WithTokenStore(...)`, every route whose path has both `{country_code}`
and `{party_id}` (e.g. `PUT /tokens/{country_code}/{party_id}/{token_uid}`) is
checked after routing: the path values must equal, ignoring case, the
`CountryCode` and `PartyID` of the `core.Party` returned by the token store, or
one of its `Identities` (a token may cover several credentials roles with
different country codes or party ids, e.g. a platform that is CPO and eMSP).
On a mismatch the server answers HTTP 403 with OCPI status 2001 and your handler
is not called, so one partner cannot push objects owned by another. Without a
token store no party is authenticated and no check is made. Hubs and proxies,
which forward on behalf of many parties through one authenticated connection,
should pass `core.WithoutPartyPathCheck()` and authorise the path themselves.
(`Party.Roles` holds role names only and is not used for the comparison.)

Mount under any prefix (the handler does relative routing):

```go
r.Handle("/ocpi/*", http.StripPrefix("/ocpi", cpo.Handler()))                       // chi
e.Any("/ocpi/*", echo.WrapHandler(http.StripPrefix("/ocpi", cpo.Handler())))        // echo
```

### eMSP client

```go
// Retries are safe by default: GET/HEAD/OPTIONS/PUT/DELETE retry on transport
// errors and 408/429/5xx; POST/PATCH retry only on 429 or when the connection
// could not be established (never on DNS "no such host"). Retry-After on
// 429/503 is honoured (capped at 30s). To retry a POST/PATCH fully, set
// ctx = core.ContextWithIdempotencyKey(ctx, key): the key is sent as the
// Idempotency-Key header on every attempt (net/http treats such requests as
// replayable). OCPI defines no idempotency, so the peer may ignore it; use one
// key per logical operation.
emsp := core.NewClient(core.WithToken(tokenA), core.WithRetry(3))

// Register: discover versions, exchange credentials.
peer, err := handshake.Register(ctx, emsp, handshake.RegisterRequest{
    PeerVersionsURL: "https://cpo.example/ocpi/versions",
    // The highest version both sides support is chosen, limited to
    // handshake.ImplementedVersions() (currently 2.2.1 only); narrow it with
    // SupportedVersions or pin one with PreferVersion. Asking only for
    // versions the package cannot speak is an error.
    SupportedVersions: []v221.VersionNumber{v221.VersionNumber221},
    OurCredentials:    ourCredentials,
})

// Rotate our token (PUT) or end the relationship (DELETE).
credURL, _ := peer.CredentialsURL()
peerCreds, err := handshake.Update(ctx, emsp, credURL, rotatedCredentials)
err = handshake.Unregister(ctx, emsp, credURL)

// Call the discovered Locations endpoint with the generated typed client.
locURL, _ := peer.Endpoint(v221.ModuleIDLocations)
page, err := v221.NewLocationsSenderClient(emsp, locURL).GetLocations(ctx, core.PageOpts{})
```

A complete, runnable version is in [`examples/dual-role`](examples/dual-role).

## Validation

```go
core.Validate(loc)                          // struct-tag layer (go-playground/validator)
err := v221.ValidateJSON("Location", raw)   // wire layer (JSON-Schema, embedded)
```

## Observability

```go
cpo := core.NewServer(core.WithMetrics(prom.New(prometheus.DefaultRegisterer)))
emsp := core.NewClient(core.WithClientMetrics(otelm))
```

## Packages

| Import | Purpose |
|---|---|
| `core` | Response envelope, pagination, token auth, routing, request IDs, retries, base client/server/mux |
| `core/status` | OCPI status codes (1xxx–4xxx) + typed `Error` |
| `core/transport` | `Doer` HTTP abstraction + in-memory fake for tests |
| `core/schema` | JSON-Schema `Validator` |
| `core/observability` (+ `metrics/{prom,otel}`) | `Metrics` interface + Prometheus/OpenTelemetry adapters |
| `v211` / `v221` / `v230` | Generated types, typed clients + server handlers, role presets, embedded JSON-Schema validator |
| `handshake` | Versions + Credentials registration |

## Versions

| Package | OCPI version | Modules |
|---|---|---|
| `v211` | 2.1.1 | locations, sessions, cdrs, tariffs, tokens, commands, credentials, versions |
| `v221` | 2.2.1 | locations, sessions, cdrs, tariffs, tokens, commands, chargingprofiles, hubclientinfo, credentials, versions |
| `v230` | 2.3.0 | v221 modules **+ bookings, payments** |

## Testing

```sh
make test        # go test ./...
make test-race   # go test -race ./...
make generate    # regenerate v211 + v221 + v230 from the vendored OpenAPI
make lint        # golangci-lint
```

See [docs/architecture.md](docs/architecture.md) for the design overview.
See [docs/simulated-time.md](docs/simulated-time.md) for running at simulated or accelerated time.
See [docs/callback-response-urls.md](docs/callback-response-urls.md) for identifiers in callback response URLs.

## License

MIT
