package core

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/shiv3/gocpi/core/observability"
	"github.com/shiv3/gocpi/core/status"
)

// context keys for values injected by the server middleware.
type (
	partyKey   struct{}
	routingKey struct{}
)

// Server is the base OCPI HTTP server. Its Handler applies auth, routing-header
// extraction, envelope-friendly panic recovery and request-ID propagation around
// the routes registered by generated RegisterXxx functions.
type Server struct {
	baseURL    string
	tokenStore TokenStore
	logger     *slog.Logger
	metrics    observability.Metrics
	mux        *Mux
	now        func() time.Time

	noPartyPathCheck bool
}

// ServerOption configures a Server.
type ServerOption func(*Server)

// NewServer returns a new Server configured by opts.
func NewServer(opts ...ServerOption) *Server {
	s := &Server{
		logger:  slog.Default(),
		metrics: observability.NoopMetrics{},
		mux:     &Mux{mux: http.NewServeMux()},
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.metrics == nil {
		s.metrics = observability.NoopMetrics{}
	}
	if s.mux == nil {
		s.mux = &Mux{mux: http.NewServeMux()}
	}
	if s.now == nil {
		s.now = time.Now
	}
	// The party/path check needs an authenticated party, so it is only active
	// when a TokenStore is configured.
	s.mux.checkPartyPath = s.tokenStore != nil && !s.noPartyPathCheck
	return s
}

// Mux returns the route registry that generated RegisterXxx functions use.
func (s *Server) Mux() *Mux { return s.mux }

// BaseURL returns the externally-visible base URL advertised to peers.
func (s *Server) BaseURL() string { return s.baseURL }

// Metrics returns the configured metrics sink.
func (s *Server) Metrics() observability.Metrics { return s.metrics }

// Handler returns the http.Handler serving the registered OCPI endpoints. It does
// relative-path routing, so it can be mounted under any prefix in net/http, chi,
// echo, etc. (use http.StripPrefix when mounting under a prefix).
func (s *Server) Handler() http.Handler {
	h := http.Handler(s.mux)
	h = s.metricsMiddleware(h)
	h = s.authMiddleware(h)
	h = s.contextMiddleware(h)
	h = s.recoverMiddleware(h)
	h = s.clockMiddleware(h)
	return h
}

// statusRecorder captures the response status code for metrics.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

// Unwrap returns the underlying ResponseWriter (http.ResponseController
// convention).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// serverClockWriter carries the Server clock; installed by clockMiddleware.
type serverClockWriter struct {
	http.ResponseWriter
	now func() time.Time
}

func (c *serverClockWriter) clockNow() time.Time { return c.now() }

// Unwrap returns the underlying ResponseWriter (http.ResponseController
// convention).
func (c *serverClockWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// clockMiddleware makes the Server clock available to WriteResponse and
// WriteError, which stamp the envelope timestamp.
func (s *Server) clockMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&serverClockWriter{ResponseWriter: w, now: s.now}, r)
	})
}

// metricsMiddleware records server request observations. It wraps the mux so the
// matched route pattern (r.Pattern) is available.
func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		s.metrics.ObserveServer(r.Method, r.Pattern, rec.status, time.Since(start))
	})
}

// recoverMiddleware converts handler panics into an OCPI 3000 error envelope.
func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("gocpi: recovered panic in handler", "panic", rec, "path", r.URL.Path)
				_ = WriteError(w, status.GenericServer("internal server error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// contextMiddleware propagates the request ID and parses OCPI routing headers.
func (s *Server) contextMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = NewRequestID()
		}
		w.Header().Set("X-Request-ID", id)

		ctx := ContextWithRequestID(r.Context(), id)
		ctx = context.WithValue(ctx, routingKey{}, ParseRouting(r.Header))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authMiddleware authenticates the request against the TokenStore (when set) and
// puts the resolved Party into the request context.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.tokenStore == nil {
			next.ServeHTTP(w, r)
			return
		}
		token, err := DecodeToken(r.Header.Get("Authorization"))
		if err != nil {
			_ = WriteError(w, &status.Error{Code: status.GenericClientError, Message: "missing or invalid Authorization header", HTTPStatus: http.StatusUnauthorized})
			return
		}
		party, ok, err := s.tokenStore.Lookup(r.Context(), token)
		if err != nil {
			_ = WriteError(w, status.GenericServer("token lookup failed"))
			return
		}
		if !ok {
			_ = WriteError(w, &status.Error{Code: status.GenericClientError, Message: "unknown token", HTTPStatus: http.StatusUnauthorized})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), partyKey{}, party)))
	})
}

// WithBaseURL sets the externally-visible base URL advertised to peers in the
// Versions endpoint and used to build client-owned-object URLs. It is
// independent of where the Handler is actually mounted.
func WithBaseURL(base string) ServerOption { return func(s *Server) { s.baseURL = base } }

// WithTokenStore sets the inbound credentials-token store.
func WithTokenStore(ts TokenStore) ServerOption { return func(s *Server) { s.tokenStore = ts } }

// WithoutPartyPathCheck disables the party/path ownership check.
//
// By default, when a TokenStore is configured, a request to a route whose
// pattern contains both {country_code} and {party_id} path wildcards (for
// example PUT /tokens/{country_code}/{party_id}/{token_uid}) is answered with
// HTTP 403 and OCPI status 2001 unless those path values equal, ignoring case
// (OCPI CiString), the CountryCode and PartyID of the authenticated Party, or of one of its
// Identities (a token may cover several credentials roles). This
// stops partner A from pushing objects that belong to partner B.
//
// Hubs and proxies authenticate one connected party but legitimately forward
// objects on behalf of many others, so for them the path never matches the
// token owner; they should pass this option and authorise the path themselves.
// Without a TokenStore there is no authenticated party and no check is done.
func WithoutPartyPathCheck() ServerOption { return func(s *Server) { s.noPartyPathCheck = true } }

// WithClock sets the clock that stamps the "timestamp" of every response
// envelope written through a handler served by this Server (WriteResponse and
// WriteError, including the generated handlers). The default is time.Now. Use
// it to run the server at simulated or accelerated time. Request latency
// metrics keep measuring wall time. A nil now keeps the default.
func WithClock(now func() time.Time) ServerOption {
	return func(s *Server) {
		if now != nil {
			s.now = now
		}
	}
}

// WithServerLogger sets the server logger.
func WithServerLogger(l *slog.Logger) ServerOption { return func(s *Server) { s.logger = l } }

// WithMetrics sets the metrics sink.
func WithMetrics(m observability.Metrics) ServerOption { return func(s *Server) { s.metrics = m } }

// PartyFromContext returns the authenticated Party for the request, if any.
func PartyFromContext(ctx context.Context) (Party, bool) {
	p, ok := ctx.Value(partyKey{}).(Party)
	return p, ok
}

// RoutingFromContext returns the OCPI routing headers parsed from the request.
func RoutingFromContext(ctx context.Context) (Routing, bool) {
	rt, ok := ctx.Value(routingKey{}).(Routing)
	return rt, ok
}

// Mux is a thin wrapper over *http.ServeMux using Go 1.22 "METHOD /pattern"
// routing, so gocpi needs no third-party router dependency.
type Mux struct {
	mux *http.ServeMux

	// checkPartyPath makes routes with {country_code} and {party_id} wildcards
	// reject requests whose path does not match the authenticated Party. It is
	// set by NewServer and read at request time.
	checkPartyPath bool
}

// Handle registers h for the given method and pattern (e.g. "GET", "/locations").
// An empty method registers the pattern for all methods.
//
// When the Mux belongs to a Server with a TokenStore (and without
// WithoutPartyPathCheck), routes whose pattern contains both {country_code} and
// {party_id} are wrapped so the path is compared with the authenticated Party
// after routing (ServeMux only sets path values once the pattern has matched).
func (m *Mux) Handle(method, pattern string, h http.HandlerFunc) {
	if hasPartyPathWildcards(pattern) {
		inner := h
		h = func(w http.ResponseWriter, r *http.Request) {
			if m.checkPartyPath {
				if p, ok := PartyFromContext(r.Context()); ok && !partyMatchesPath(p, r) {
					_ = WriteError(w, &status.Error{
						Code:       status.InvalidParameters,
						Message:    "country_code/party_id in the path do not match the authenticated party",
						HTTPStatus: http.StatusForbidden,
					})
					return
				}
			}
			inner(w, r)
		}
	}
	if method == "" {
		m.mux.Handle(pattern, h)
		return
	}
	m.mux.Handle(method+" "+pattern, h)
}

// ServeHTTP implements http.Handler.
func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mux.ServeHTTP(w, r)
}

// hasPartyPathWildcards reports whether pattern has both {country_code} and
// {party_id} wildcards.
func hasPartyPathWildcards(pattern string) bool {
	return strings.Contains(pattern, "{country_code}") && strings.Contains(pattern, "{party_id}")
}

// partyMatchesPath compares the request's {country_code}/{party_id} path values
// with the party's primary pair and each of its Identities, ignoring case. It
// fails closed: no match means false. Party.Roles holds role names only and plays
// no part.
func partyMatchesPath(p Party, r *http.Request) bool {
	cc, pid := r.PathValue("country_code"), r.PathValue("party_id")
	if strings.EqualFold(cc, p.CountryCode) && strings.EqualFold(pid, p.PartyID) {
		return true
	}
	for _, id := range p.Identities {
		if strings.EqualFold(cc, id.CountryCode) && strings.EqualFold(pid, id.PartyID) {
			return true
		}
	}
	return false
}
