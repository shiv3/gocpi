package core

import (
	"context"
	"strings"

	"github.com/oklog/ulid/v2"
)

// requestIDKey is the context key under which the request ID is stored.
type requestIDKey struct{}

// NewRequestID returns a new unique message ID (ULID) for the X-Request-ID /
// X-Correlation-ID headers (OCPI 2.2.1 §4.2).
func NewRequestID() string {
	return ulid.Make().String()
}

// ContextWithRequestID returns a copy of ctx carrying the given request ID.
func ContextWithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestIDFromContext returns the request ID carried by ctx, or "" if none.
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// idempotencyKeyKey is the context key under which the idempotency key is stored.
type idempotencyKeyKey struct{}

// ContextWithIdempotencyKey returns a copy of ctx carrying an idempotency key
// for Client.Do. The key is sent as the Idempotency-Key header on every attempt
// of the call (the same value each time), and a request that carries a key is
// treated as idempotent: it is retried like GET or PUT (transport errors and
// 408/429/500/502/503/504), whatever its method. This follows the net/http
// convention, where a request with an Idempotency-Key or X-Idempotency-Key
// header is considered replayable even for POST.
//
// OCPI itself defines no idempotency mechanism, so the peer may ignore the
// header. Setting a key is the caller's assertion that repeating the request is
// safe or will be deduplicated. Use one key per logical operation and never
// reuse it across operations.
//
// A key that is empty after strings.TrimSpace has no effect: no header is sent
// and the method rule applies as usual.
func ContextWithIdempotencyKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, idempotencyKeyKey{}, key)
}

// idempotencyKeyFromContext returns the trimmed idempotency key carried by ctx,
// or "" if none was set.
func idempotencyKeyFromContext(ctx context.Context) string {
	k, _ := ctx.Value(idempotencyKeyKey{}).(string)
	return strings.TrimSpace(k)
}
