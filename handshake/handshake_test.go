package handshake

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/shiv3/gocpi/core/transport"
	"github.com/shiv3/gocpi/v221"
	"github.com/stretchr/testify/require"
)

// TestRegistrationLoopback drives the full Versions + Credentials handshake
// between two in-process gocpi platforms over the in-memory fake transport,
// exercising the core server/client, the response envelope, and the generated
// v221 types end to end.
func TestRegistrationLoopback(t *testing.T) {
	const baseB = "http://b.test/ocpi"

	bCreds := v221.Credentials{
		Token: "TOKEN_C_FROM_B",
		URL:   baseB + "/versions",
		Roles: []v221.CredentialsRole{{
			Role:            v221.RoleCpo,
			PartyID:         "BBB",
			CountryCode:     "NL",
			BusinessDetails: v221.BusinessDetails{Name: "Party B"},
		}},
	}

	// Party B (a CPO) serves the configuration endpoints.
	var received v221.Credentials
	srvB := core.NewServer(core.WithBaseURL(baseB))
	require.NoError(t, Mount(srvB.Mux(), ServerConfig{
		BaseURL:  baseB,
		Versions: []v221.Version{{Version: v221.VersionNumber221, URL: baseB + "/2.2.1"}},
		Details: func(v v221.VersionNumber) (v221.VersionDetails, bool) {
			if v != v221.VersionNumber221 {
				return v221.VersionDetails{}, false
			}
			return v221.VersionDetails{
				Version: v221.VersionNumber221,
				Endpoints: []v221.Endpoint{{
					Identifier: v221.ModuleIDCredentials,
					Role:       v221.InterfaceRoleReceiver,
					URL:        baseB + "/2.2.1/credentials",
				}},
			}, true
		},
		OnRegister: func(_ context.Context, peer v221.Credentials) (v221.Credentials, error) {
			received = peer
			return bCreds, nil
		},
	}))

	// Party A (an eMSP) registers with B over the in-memory transport.
	clientA := core.NewClient(
		core.WithHTTPClient(transport.NewFake(srvB.Handler())),
		core.WithToken("TOKEN_A"),
	)
	aCreds := v221.Credentials{
		Token: "TOKEN_B_FROM_A",
		URL:   "http://a.test/ocpi/versions",
		Roles: []v221.CredentialsRole{{
			Role:            v221.RoleEmsp,
			PartyID:         "AAA",
			CountryCode:     "DE",
			BusinessDetails: v221.BusinessDetails{Name: "Party A"},
		}},
	}

	peer, err := Register(context.Background(), clientA, RegisterRequest{
		PeerVersionsURL: baseB + "/versions",
		PreferVersion:   v221.VersionNumber221,
		OurCredentials:  aCreds,
	})
	require.NoError(t, err)

	// A learned B's negotiated version, endpoints and new token.
	require.Equal(t, v221.VersionNumber221, peer.Version)
	require.Equal(t, "TOKEN_C_FROM_B", peer.Credentials.Token)
	credURL, ok := peer.Endpoint(v221.ModuleIDCredentials)
	require.True(t, ok)
	require.Equal(t, baseB+"/2.2.1/credentials", credURL)

	// B received A's credentials during registration.
	require.Equal(t, "TOKEN_B_FROM_A", received.Token)
	require.Len(t, received.Roles, 1)
	require.Equal(t, "AAA", received.Roles[0].PartyID)
	require.Equal(t, v221.RoleEmsp, received.Roles[0].Role)
}

func testServer(t *testing.T, cfg ServerConfig, versions ...v221.Version) *core.Server {
	t.Helper()
	const base = "http://b.test/ocpi"
	cfg.BaseURL = base
	if versions == nil {
		versions = []v221.Version{{Version: v221.VersionNumber221, URL: base + "/2.2.1"}}
	}
	cfg.Versions = versions
	cfg.Details = func(v v221.VersionNumber) (v221.VersionDetails, bool) {
		return v221.VersionDetails{Version: v, Endpoints: []v221.Endpoint{{
			Identifier: v221.ModuleIDCredentials,
			Role:       v221.InterfaceRoleReceiver,
			URL:        base + "/" + string(v) + "/credentials",
		}}}, true
	}
	srv := core.NewServer(core.WithBaseURL(base))
	require.NoError(t, Mount(srv.Mux(), cfg))
	return srv
}

func do(t *testing.T, srv *core.Server, method, body string) (int, map[string]any, http.Header) {
	t.Helper()
	req := httptest.NewRequest(method, "http://b.test/ocpi/2.2.1/credentials", strings.NewReader(body))
	rec := httptest.NewRecorder()
	srv.Mux().ServeHTTP(rec, req)
	var env map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return rec.Code, env, rec.Header()
}

const credBody = `{"token":"T","url":"http://a.test/ocpi/versions","roles":[]}`

func TestCallbackStatusErrorPassesThrough(t *testing.T) {
	srv := testServer(t, ServerConfig{
		OnRegister: func(context.Context, v221.Credentials) (v221.Credentials, error) {
			return v221.Credentials{}, fmt.Errorf("wrapped: %w", &status.Error{Code: status.GenericClientError, Message: "already registered", HTTPStatus: http.StatusMethodNotAllowed})
		},
	})
	code, env, _ := do(t, srv, http.MethodPost, credBody)
	require.Equal(t, http.StatusMethodNotAllowed, code)
	require.EqualValues(t, 2000, env["status_code"])
	require.Equal(t, "already registered", env["status_message"])

	srv = testServer(t, ServerConfig{
		OnRegister: func(context.Context, v221.Credentials) (v221.Credentials, error) {
			return v221.Credentials{}, status.New(status.UnableToUseClientAPI, "cannot reach your versions")
		},
	})
	code, env, _ = do(t, srv, http.MethodPost, credBody)
	require.Equal(t, http.StatusOK, code)
	require.EqualValues(t, 3001, env["status_code"])
}

func TestCallbackPlainErrorIsHidden(t *testing.T) {
	var logs bytes.Buffer
	srv := testServer(t, ServerConfig{
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
		OnRegister: func(context.Context, v221.Credentials) (v221.Credentials, error) {
			return v221.Credentials{}, errors.New("db password=hunter2 failed")
		},
	})
	code, env, _ := do(t, srv, http.MethodPost, credBody)
	require.Equal(t, http.StatusInternalServerError, code)
	require.EqualValues(t, 3000, env["status_code"])
	require.NotContains(t, env["status_message"], "hunter2")
	require.Contains(t, logs.String(), "hunter2")
}

func TestCredentialsMethods(t *testing.T) {
	creds := v221.Credentials{Token: "OURS", URL: "http://b.test/ocpi/versions", Roles: []v221.CredentialsRole{}}
	var deleted bool
	srv := testServer(t, ServerConfig{
		OnRegister: func(context.Context, v221.Credentials) (v221.Credentials, error) { return creds, nil },
		OnGet:      func(context.Context) (v221.Credentials, error) { return creds, nil },
		OnUpdate: func(_ context.Context, p v221.Credentials) (v221.Credentials, error) {
			c := creds
			c.Token = "ROTATED_FOR_" + p.Token
			return c, nil
		},
		OnDelete: func(context.Context) error { deleted = true; return nil },
	})
	code, env, _ := do(t, srv, http.MethodGet, "")
	require.Equal(t, 200, code)
	require.Equal(t, "OURS", env["data"].(map[string]any)["token"])

	code, env, _ = do(t, srv, http.MethodPut, credBody)
	require.Equal(t, 200, code)
	require.Equal(t, "ROTATED_FOR_T", env["data"].(map[string]any)["token"])

	code, env, _ = do(t, srv, http.MethodDelete, "")
	require.Equal(t, 200, code)
	require.EqualValues(t, 1000, env["status_code"])
	require.True(t, deleted)
}

func TestUnsetCallbacksAnswer405(t *testing.T) {
	srv := testServer(t, ServerConfig{
		OnRegister: func(context.Context, v221.Credentials) (v221.Credentials, error) { return v221.Credentials{}, nil },
	})
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		code, env, h := do(t, srv, m, credBody)
		require.Equal(t, http.StatusMethodNotAllowed, code, m)
		require.EqualValues(t, 2000, env["status_code"], m)
		require.Equal(t, "POST", h.Get("Allow"))
	}
	srv = testServer(t, ServerConfig{})
	code, _, _ := do(t, srv, http.MethodPost, credBody)
	require.Equal(t, http.StatusMethodNotAllowed, code)
}

func TestClientUpdateAndUnregister(t *testing.T) {
	var deleted bool
	srv := testServer(t, ServerConfig{
		OnRegister: func(context.Context, v221.Credentials) (v221.Credentials, error) {
			return v221.Credentials{Token: "T1", URL: "u", Roles: []v221.CredentialsRole{}}, nil
		},
		OnUpdate: func(context.Context, v221.Credentials) (v221.Credentials, error) {
			return v221.Credentials{Token: "T2", URL: "u", Roles: []v221.CredentialsRole{}}, nil
		},
		OnDelete: func(context.Context) error { deleted = true; return nil },
	})
	c := core.NewClient(core.WithHTTPClient(transport.NewFake(srv.Handler())), core.WithToken("X"))
	peer, err := Register(context.Background(), c, RegisterRequest{PeerVersionsURL: "http://b.test/ocpi/versions"})
	require.NoError(t, err)
	u, ok := peer.CredentialsURL()
	require.True(t, ok)

	out, err := Update(context.Background(), c, u, v221.Credentials{Token: "N", URL: "x", Roles: []v221.CredentialsRole{}})
	require.NoError(t, err)
	require.Equal(t, "T2", out.Token)

	require.NoError(t, Unregister(context.Background(), c, u))
	require.True(t, deleted)

	// Unset OnGet surfaces as an error carrying the 405.
	srv2 := testServer(t, ServerConfig{})
	c2 := core.NewClient(core.WithHTTPClient(transport.NewFake(srv2.Handler())), core.WithToken("X"))
	err = Unregister(context.Background(), c2, u)
	var se *status.Error
	require.ErrorAs(t, err, &se)
	require.Equal(t, http.StatusMethodNotAllowed, se.HTTPStatus)
}

func TestCompareVersions(t *testing.T) {
	require.Equal(t, 1, CompareVersions("2.2.1", "2.1.1"))
	require.Equal(t, 1, CompareVersions("2.3.0", "2.2.1"))
	require.Equal(t, 1, CompareVersions("2.10", "2.9"))
	require.Equal(t, 0, CompareVersions("2.2", "2.2.0"))
	require.Equal(t, -1, CompareVersions("2.1.1", "2.2"))
	require.Equal(t, -1, CompareVersions("bogus", "2.0"))
}

func TestSelectVersionGeneric(t *testing.T) {
	offered := []v221.Version{
		{Version: "2.1.1", URL: "a"}, {Version: "2.3.0", URL: "b"}, {Version: "2.2.1", URL: "c"},
	}
	v, ok := SelectVersion(offered, nil)
	require.True(t, ok)
	require.EqualValues(t, "2.3.0", v.Version)
	v, ok = SelectVersion(offered, []v221.VersionNumber{"2.1.1", "2.2.1"})
	require.True(t, ok)
	require.EqualValues(t, "2.2.1", v.Version)
}

func TestVersionNegotiation(t *testing.T) {
	const base = "http://b.test/ocpi"
	ctx := context.Background()
	newClient := func(versions ...v221.Version) *core.Client {
		srv := testServer(t, ServerConfig{}, versions...)
		return core.NewClient(core.WithHTTPClient(transport.NewFake(srv.Handler())), core.WithToken("X"))
	}
	all := []v221.Version{
		{Version: "2.1.1", URL: base + "/2.1.1"},
		{Version: "2.3.0", URL: base + "/2.3.0"},
		{Version: "2.2.1", URL: base + "/2.2.1"},
	}

	// Peer offers 2.3.0 and 2.2.1: only the implemented 2.2.1 is chosen.
	det, err := Discover(ctx, newClient(all...), base+"/versions")
	require.NoError(t, err)
	require.EqualValues(t, "2.2.1", det.Version)

	det, err = Discover(ctx, newClient(all...), base+"/versions", "2.3.0", "2.2.1")
	require.NoError(t, err)
	require.EqualValues(t, "2.2.1", det.Version)

	// Peer offers only 2.3.0: error.
	_, err = Discover(ctx, newClient(all[1]), base+"/versions")
	require.Error(t, err)

	// Caller asks for a version this package cannot speak: error, before any request.
	_, err = Discover(ctx, newClient(all...), base+"/versions", "2.1.1")
	require.ErrorContains(t, err, "not implemented")
	_, err = Register(ctx, newClient(all...), RegisterRequest{PeerVersionsURL: base + "/versions", PreferVersion: "2.3.0"})
	require.ErrorContains(t, err, "not implemented")
}

func TestPeerEndpointForRole(t *testing.T) {
	p := Peer{Endpoints: []v221.Endpoint{
		{Identifier: v221.ModuleIDTokens, Role: v221.InterfaceRoleSender, URL: "https://peer/tokens-sender"},
		{Identifier: v221.ModuleIDTokens, Role: v221.InterfaceRoleReceiver, URL: "https://peer/tokens-receiver"},
		{Identifier: v221.ModuleIDLocations, Role: v221.InterfaceRoleSender, URL: "https://peer/locations"},
	}}

	u, ok := p.EndpointForRole(v221.ModuleIDTokens, v221.InterfaceRoleReceiver)
	require.True(t, ok)
	require.Equal(t, "https://peer/tokens-receiver", u)
	u, ok = p.EndpointForRole(v221.ModuleIDTokens, v221.InterfaceRoleSender)
	require.True(t, ok)
	require.Equal(t, "https://peer/tokens-sender", u)

	_, ok = p.EndpointForRole(v221.ModuleIDLocations, v221.InterfaceRoleReceiver)
	require.False(t, ok, "module advertised only as SENDER")

	// Endpoint keeps returning the first match, whatever the role.
	u, ok = p.Endpoint(v221.ModuleIDTokens)
	require.True(t, ok)
	require.Equal(t, "https://peer/tokens-sender", u)
}
