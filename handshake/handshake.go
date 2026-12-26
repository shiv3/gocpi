// Package handshake implements the OCPI Versions + Credentials registration
// handshake (OCPI 2.2.1 §6 and §7) on top of the core transport. It is
// role-agnostic: every OCPI platform both serves these configuration endpoints
// and calls them on its peers.
//
// Server side: Mount serves GET /versions, GET /{version} and the credentials
// interface (GET, POST, PUT, DELETE /{version}/credentials). Every credentials
// method is backed by an optional callback in ServerConfig; a method whose
// callback is nil answers HTTP 405 Method Not Allowed. A callback may return a
// *status.Error to choose the OCPI status code and HTTP status sent to the
// peer (for example 405 when the peer is already registered, or 3001 when its
// API cannot be used); any other error is logged and answered with a generic
// 3000, never leaking its text to the peer.
//
// Client side: Discover and Register negotiate the highest version both sides
// support (compared numerically), limited to ImplementedVersions, Update rotates credentials with PUT and
// Unregister ends the relationship with DELETE.
//
// The package currently works on the OCPI 2.2.1 types (v221); generic support
// for 2.1.1 and 2.3.0 is future work.
package handshake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/shiv3/gocpi/v221"
)

// Peer is the outcome of registering with another OCPI platform: the negotiated
// version, the peer's advertised endpoints, and the credentials (including the
// token to use for subsequent requests) the peer returned.
type Peer struct {
	Version     v221.VersionNumber
	Endpoints   []v221.Endpoint
	Credentials v221.Credentials
}

// Endpoint returns the URL the peer advertised for the given module, if any.
// It ignores the interface role and returns the first match, so for a peer
// that exposes both the SENDER and the RECEIVER interface of a module use
// EndpointForRole.
func (p Peer) Endpoint(id v221.ModuleID) (string, bool) {
	for _, e := range p.Endpoints {
		if e.Identifier == id {
			return e.URL, true
		}
	}
	return "", false
}

// EndpointForRole returns the URL the peer advertised for the given module and
// interface role (SENDER or RECEIVER), if any. The role is the peer's own
// interface role: a CPO's SENDER interface is where an eMSP pulls from, its
// RECEIVER interface is where an eMSP pushes to.
func (p Peer) EndpointForRole(id v221.ModuleID, role v221.InterfaceRole) (string, bool) {
	for _, e := range p.Endpoints {
		if e.Identifier == id && e.Role == role {
			return e.URL, true
		}
	}
	return "", false
}

// ServerConfig configures the configuration-module endpoints served by Mount.
type ServerConfig struct {
	// BaseURL is this platform's externally-visible OCPI base URL, e.g.
	// "https://example.com/ocpi". Its path determines the registered routes.
	BaseURL string
	// Versions is advertised at GET {base}/versions.
	Versions []v221.Version
	// Details returns the VersionDetails for a requested version number.
	Details func(v221.VersionNumber) (v221.VersionDetails, bool)
	// Logger receives the real cause of callback errors that are not a
	// *status.Error. It defaults to slog.Default().
	Logger *slog.Logger

	// OnRegister handles an inbound credentials POST (registration). It receives
	// the caller's credentials and returns this platform's credentials — with a
	// freshly generated token — to hand back. Return a 405 *status.Error when
	// the caller is already registered. When nil, POST answers 405.
	OnRegister func(ctx context.Context, peer v221.Credentials) (v221.Credentials, error)
	// OnGet handles an inbound credentials GET and returns this platform's
	// credentials. When nil, GET answers 405.
	OnGet func(ctx context.Context) (v221.Credentials, error)
	// OnUpdate handles an inbound credentials PUT (update / token rotation). It
	// receives the caller's updated credentials and returns this platform's
	// updated credentials with a new token. Return a 405 *status.Error when the
	// caller is not registered. When nil, PUT answers 405.
	OnUpdate func(ctx context.Context, peer v221.Credentials) (v221.Credentials, error)
	// OnDelete handles an inbound credentials DELETE (unregistration). Return a
	// 405 *status.Error when the caller is not registered. When nil, DELETE
	// answers 405.
	OnDelete func(ctx context.Context) error
}

// Mount registers the Versions and Credentials endpoints on mux at the path of
// cfg.BaseURL.
func Mount(mux *core.Mux, cfg ServerConfig) error {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil {
		return fmt.Errorf("handshake: invalid BaseURL: %w", err)
	}
	base := strings.TrimRight(u.Path, "/")
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	allowed := []string{}
	if cfg.OnGet != nil {
		allowed = append(allowed, http.MethodGet)
	}
	if cfg.OnRegister != nil {
		allowed = append(allowed, http.MethodPost)
	}
	if cfg.OnUpdate != nil {
		allowed = append(allowed, http.MethodPut)
	}
	if cfg.OnDelete != nil {
		allowed = append(allowed, http.MethodDelete)
	}
	notAllowed := func(w http.ResponseWriter) {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		_ = core.WriteError(w, &status.Error{
			Code:       status.GenericClientError,
			Message:    "method not allowed",
			HTTPStatus: http.StatusMethodNotAllowed,
		})
	}
	fail := func(w http.ResponseWriter, r *http.Request, err error) {
		var se *status.Error
		if errors.As(err, &se) {
			_ = core.WriteError(w, se)
			return
		}
		logger.Error("handshake: credentials callback failed", "method", r.Method, "path", r.URL.Path, "error", err)
		_ = core.WriteError(w, status.GenericServer("internal server error"))
	}
	// withPeer wraps a callback that takes the caller's credentials in the body.
	withPeer := func(fn func(context.Context, v221.Credentials) (v221.Credentials, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if fn == nil {
				notAllowed(w)
				return
			}
			var peer v221.Credentials
			if err := json.NewDecoder(r.Body).Decode(&peer); err != nil {
				_ = core.WriteError(w, status.GenericClient("invalid credentials body"))
				return
			}
			out, err := fn(r.Context(), peer)
			if err != nil {
				fail(w, r, err)
				return
			}
			_ = core.WriteResponse(w, http.StatusOK, out, status.Success, "")
		}
	}

	mux.Handle(http.MethodGet, base+"/versions", func(w http.ResponseWriter, _ *http.Request) {
		_ = core.WriteResponse(w, http.StatusOK, cfg.Versions, status.Success, "")
	})

	mux.Handle(http.MethodGet, base+"/{version}", func(w http.ResponseWriter, r *http.Request) {
		d, ok := cfg.Details(v221.VersionNumber(r.PathValue("version")))
		if !ok {
			_ = core.WriteError(w, &status.Error{Code: status.UnsupportedVersion, Message: "unsupported version", HTTPStatus: http.StatusNotFound})
			return
		}
		_ = core.WriteResponse(w, http.StatusOK, d, status.Success, "")
	})

	cred := base + "/{version}/credentials"
	mux.Handle(http.MethodPost, cred, withPeer(cfg.OnRegister))
	mux.Handle(http.MethodPut, cred, withPeer(cfg.OnUpdate))
	mux.Handle(http.MethodGet, cred, func(w http.ResponseWriter, r *http.Request) {
		if cfg.OnGet == nil {
			notAllowed(w)
			return
		}
		out, err := cfg.OnGet(r.Context())
		if err != nil {
			fail(w, r, err)
			return
		}
		_ = core.WriteResponse(w, http.StatusOK, out, status.Success, "")
	})
	mux.Handle(http.MethodDelete, cred, func(w http.ResponseWriter, r *http.Request) {
		if cfg.OnDelete == nil {
			notAllowed(w)
			return
		}
		if err := cfg.OnDelete(r.Context()); err != nil {
			fail(w, r, err)
			return
		}
		_ = core.WriteResponse[any](w, http.StatusOK, nil, status.Success, "")
	})
	return nil
}

// RegisterRequest holds the inputs for registering with a peer.
type RegisterRequest struct {
	PeerVersionsURL string
	// PreferVersion, when set, pins registration to exactly this version and
	// fails if the peer does not offer it. It takes precedence over
	// SupportedVersions.
	PreferVersion v221.VersionNumber
	// SupportedVersions restricts negotiation to these versions; the highest one
	// the peer also offers is used. Only versions in ImplementedVersions can be
	// negotiated: listing or pinning none of them is an error. When both
	// PreferVersion and SupportedVersions are empty, the highest implemented
	// version the peer offers is used.
	SupportedVersions []v221.VersionNumber
	OurCredentials    v221.Credentials
}

// parseVersion splits a dotted numeric version ("2.2.1") into its components.
func parseVersion(v v221.VersionNumber) ([]int, bool) {
	parts := strings.Split(string(v), ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// CompareVersions compares two dotted numeric OCPI version numbers and returns
// -1, 0 or +1. Components are compared as integers, so "2.10" > "2.9"; missing
// trailing components count as zero. A version that does not parse sorts below
// every valid one.
func CompareVersions(a, b v221.VersionNumber) int {
	pa, oka := parseVersion(a)
	pb, okb := parseVersion(b)
	switch {
	case !oka && !okb:
		return 0
	case !oka:
		return -1
	case !okb:
		return 1
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// SelectVersion returns the highest of the offered versions that is also in
// supported (all valid offered versions when supported is empty). Versions that
// are not dotted numbers are never selected.
func SelectVersion(offered []v221.Version, supported []v221.VersionNumber) (v221.Version, bool) {
	cands := make([]v221.Version, 0, len(offered))
	for _, v := range offered {
		if _, ok := parseVersion(v.Version); !ok || v.URL == "" {
			continue
		}
		if len(supported) > 0 {
			found := false
			for _, s := range supported {
				if CompareVersions(s, v.Version) == 0 {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		cands = append(cands, v)
	}
	if len(cands) == 0 {
		return v221.Version{}, false
	}
	sort.SliceStable(cands, func(i, j int) bool { return CompareVersions(cands[i].Version, cands[j].Version) > 0 })
	return cands[0], true
}

// ImplementedVersions returns the OCPI versions whose message shapes this
// package can speak (currently only 2.2.1). Negotiation never selects a
// version outside this list.
func ImplementedVersions() []v221.VersionNumber {
	return []v221.VersionNumber{v221.VersionNumber221}
}

// effectiveVersions intersects a caller-supplied list with ImplementedVersions
// (an empty list means all implemented versions) and errors when nothing is left.
func effectiveVersions(requested []v221.VersionNumber) ([]v221.VersionNumber, error) {
	impl := ImplementedVersions()
	if len(requested) == 0 {
		return impl, nil
	}
	var out []v221.VersionNumber
	for _, r := range requested {
		for _, i := range impl {
			if CompareVersions(r, i) == 0 {
				out = append(out, i)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("handshake: requested versions %v are not implemented (implemented: %v)", requested, impl)
	}
	return out, nil
}

// Discover fetches the peer's supported versions, selects the highest version
// that is offered by the peer, implemented by this package (see
// ImplementedVersions) and, when supported is non-empty, listed in supported,
// and returns its details (endpoints). Passing a single version keeps the
// "exactly this version" behaviour. It errors when supported contains no
// implemented version or the peer offers none of the candidates.
func Discover(ctx context.Context, c *core.Client, versionsURL string, supported ...v221.VersionNumber) (v221.VersionDetails, error) {
	supported, err := effectiveVersions(supported)
	if err != nil {
		return v221.VersionDetails{}, err
	}
	resp, err := c.Do(ctx, http.MethodGet, versionsURL, nil)
	if err != nil {
		return v221.VersionDetails{}, err
	}
	vs, err := core.Decode[[]v221.Version](resp)
	if err != nil {
		return v221.VersionDetails{}, err
	}
	sel, ok := SelectVersion(vs.Data, supported)
	if !ok {
		return v221.VersionDetails{}, fmt.Errorf("handshake: peer offers no mutually supported version (supported: %v)", supported)
	}
	resp2, err := c.Do(ctx, http.MethodGet, sel.URL, nil)
	if err != nil {
		return v221.VersionDetails{}, err
	}
	det, err := core.Decode[v221.VersionDetails](resp2)
	if err != nil {
		return v221.VersionDetails{}, err
	}
	return det.Data, nil
}

// CredentialsURL returns the peer's credentials endpoint URL, if advertised.
func (p Peer) CredentialsURL() (string, bool) {
	return p.Endpoint(v221.ModuleIDCredentials)
}

// Register performs the client side of the OCPI registration handshake: discover
// the peer's endpoints (negotiating the highest mutually supported version, see
// RegisterRequest), POST our credentials to the peer's Credentials endpoint, and
// return the resulting Peer.
func Register(ctx context.Context, c *core.Client, req RegisterRequest) (*Peer, error) {
	supported := req.SupportedVersions
	if req.PreferVersion != "" {
		supported = []v221.VersionNumber{req.PreferVersion}
	}
	det, err := Discover(ctx, c, req.PeerVersionsURL, supported...)
	if err != nil {
		return nil, err
	}
	var credURL string
	for _, e := range det.Endpoints {
		if e.Identifier == v221.ModuleIDCredentials {
			credURL = e.URL
		}
	}
	if credURL == "" {
		return nil, errors.New("handshake: peer advertises no credentials endpoint")
	}
	resp, err := c.Do(ctx, http.MethodPost, credURL, req.OurCredentials)
	if err != nil {
		return nil, err
	}
	out, err := core.Decode[v221.Credentials](resp)
	if err != nil {
		return nil, err
	}
	return &Peer{Version: det.Version, Endpoints: det.Endpoints, Credentials: out.Data}, nil
}

// Update sends our updated credentials (for example a rotated token) to the
// peer's credentials endpoint with PUT and returns the peer's updated
// credentials. credentialsURL is typically Peer.CredentialsURL().
func Update(ctx context.Context, c *core.Client, credentialsURL string, ours v221.Credentials) (v221.Credentials, error) {
	resp, err := c.Do(ctx, http.MethodPut, credentialsURL, ours)
	if err != nil {
		return v221.Credentials{}, err
	}
	out, err := core.Decode[v221.Credentials](resp)
	if err != nil {
		return v221.Credentials{}, err
	}
	return out.Data, nil
}

// Unregister tells the peer, with DELETE on its credentials endpoint, that the
// credentials it holds are invalid and the relationship has ended.
func Unregister(ctx context.Context, c *core.Client, credentialsURL string) error {
	resp, err := c.Do(ctx, http.MethodDelete, credentialsURL, nil)
	if err != nil {
		return err
	}
	_, err = core.Decode[json.RawMessage](resp)
	return err
}
