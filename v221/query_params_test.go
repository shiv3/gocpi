package v221_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/shiv3/gocpi/v221"
	"github.com/stretchr/testify/require"
)

// cpReceiver records the query parameters the generated handler hands over.
type cpReceiver struct {
	mu          sync.Mutex
	duration    int
	responseURL string
	calls       int
}

func (h *cpReceiver) GetActiveChargingProfile(_ context.Context, _ string, duration int, responseURL string) (v221.ChargingProfileResponse, *status.Error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls++
	h.duration, h.responseURL = duration, responseURL
	return v221.ChargingProfileResponse{Result: v221.ChargingProfileResponseTypeAccepted, Timeout: 10}, nil
}

func (h *cpReceiver) PutChargingProfile(context.Context, string, v221.SetChargingProfile) (v221.ChargingProfileResponse, *status.Error) {
	return v221.ChargingProfileResponse{}, status.GenericServer("unused")
}

func (h *cpReceiver) DeleteChargingProfile(_ context.Context, _ string, responseURL string) (v221.ChargingProfileResponse, *status.Error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls++
	h.responseURL = responseURL
	return v221.ChargingProfileResponse{Result: v221.ChargingProfileResponseTypeAccepted, Timeout: 10}, nil
}

func TestChargingProfilesReceiverQueryParams(t *testing.T) {
	h := &cpReceiver{}
	srv := core.NewServer()
	v221.RegisterChargingprofilesReceiver(srv.Mux(), "/ocpi/2.2.1/chargingprofiles", h)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	client := v221.NewChargingprofilesReceiverClient(core.NewClient(), ts.URL+"/ocpi/2.2.1/chargingprofiles")
	ctx := context.Background()

	// A response_url carrying its own query string must survive escaping.
	const cb = "https://emsp.example/cb/42?x=1&y=a b"
	resp, err := client.GetActiveChargingProfile(ctx, "S1", 300, cb)
	require.NoError(t, err)
	require.Equal(t, v221.ChargingProfileResponseTypeAccepted, resp.Result)
	require.Equal(t, 300, h.duration)
	require.Equal(t, cb, h.responseURL)

	_, err = client.DeleteChargingProfile(ctx, "S1", cb)
	require.NoError(t, err)
	require.Equal(t, cb, h.responseURL)
}

func TestChargingProfilesReceiverMissingQueryParam(t *testing.T) {
	h := &cpReceiver{}
	srv := core.NewServer()
	v221.RegisterChargingprofilesReceiver(srv.Mux(), "/cp", h)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	for _, tc := range []struct{ method, query string }{
		{http.MethodGet, ""},                                    // both missing
		{http.MethodGet, "?duration=60"},                        // response_url missing
		{http.MethodGet, "?response_url=http://x/cb"},           // duration missing
		{http.MethodGet, "?duration=abc&response_url=http://x"}, // duration not an integer
		{http.MethodDelete, ""},                                 // response_url missing
	} {
		req, err := http.NewRequest(tc.method, ts.URL+"/cp/S1"+tc.query, nil)
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.Equal(t, http.StatusBadRequest, resp.StatusCode, "%s %s", tc.method, tc.query)
		var env struct {
			StatusCode int `json:"status_code"`
		}
		require.NoError(t, json.Unmarshal(body, &env))
		require.Equal(t, int(status.InvalidParameters), env.StatusCode, "%s %s", tc.method, tc.query)
	}
	require.Zero(t, h.calls, "handler must not run when a required parameter is missing")
}

// cpSender records the callback body the generated handler decodes.
type cpSender struct {
	mu  sync.Mutex
	got []v221.ActiveChargingProfileResult
}

func (h *cpSender) PostChargingProfileCallback(_ context.Context, body v221.ActiveChargingProfileResult) *status.Error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.got = append(h.got, body)
	return nil
}

func (h *cpSender) PutActiveChargingProfile(context.Context, string, v221.ActiveChargingProfile) *status.Error {
	return nil
}

func TestChargingProfilesCallbackPostsBodyToResponseURL(t *testing.T) {
	h := &cpSender{}
	srv := core.NewServer()
	v221.RegisterChargingprofilesSender(srv.Mux(), "/ocpi/2.2.1/chargingprofiles", h)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// The client is bound to an unusable base: the callback must go to the
	// response_url only, never to base+"/response".
	client := v221.NewChargingprofilesSenderClient(core.NewClient(), "http://127.0.0.1:1/never")
	ctx := context.Background()
	responseURL := ts.URL + "/ocpi/2.2.1/chargingprofiles/response"

	// ChargingProfileResult and ClearProfileResult only carry "result".
	require.NoError(t, client.PostChargingProfileCallback(ctx, responseURL, v221.ChargingProfileResult{Result: v221.ChargingProfileResultTypeAccepted}))
	require.NoError(t, client.PostChargingProfileCallback(ctx, responseURL, v221.ClearProfileResult{Result: v221.ChargingProfileResultTypeUnknown}))
	// ActiveChargingProfileResult also carries the profile.
	active := v221.ActiveChargingProfileResult{
		Result:  v221.ChargingProfileResultTypeAccepted,
		Profile: &v221.ActiveChargingProfile{ChargingProfile: v221.ChargingProfile{ChargingRateUnit: v221.ChargingRateUnitA}},
	}
	require.NoError(t, client.PostChargingProfileCallback(ctx, responseURL, active))

	require.Len(t, h.got, 3)
	require.Equal(t, v221.ChargingProfileResultTypeAccepted, h.got[0].Result)
	require.Equal(t, v221.ChargingProfileResultTypeUnknown, h.got[1].Result)
	require.Nil(t, h.got[1].Profile)
	require.NotNil(t, h.got[2].Profile)
	require.Equal(t, v221.ChargingRateUnitA, h.got[2].Profile.ChargingProfile.ChargingRateUnit)
}

// tokReceiver records the optional "type" query parameter.
type tokReceiver struct{ typ *v221.TokenType }

func (h *tokReceiver) GetToken(_ context.Context, _, _, _ string, opts v221.TokensReceiverGetTokenOpts) (v221.Token, *status.Error) {
	h.typ = opts.Type
	return v221.Token{UID: "T1"}, nil
}

func (h *tokReceiver) PutToken(context.Context, string, string, string, v221.Token, v221.TokensReceiverPutTokenOpts) *status.Error {
	return nil
}

func (h *tokReceiver) PatchToken(context.Context, string, string, string, v221.TokenPatch, v221.TokensReceiverPatchTokenOpts) *status.Error {
	return nil
}

func TestTokensReceiverOptionalTypeParam(t *testing.T) {
	h := &tokReceiver{}
	srv := core.NewServer()
	v221.RegisterTokensReceiver(srv.Mux(), "/tokens", h)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	client := v221.NewTokensReceiverClient(core.NewClient(), ts.URL+"/tokens")
	ctx := context.Background()

	_, err := client.GetToken(ctx, "NL", "TNM", "T1", v221.TokensReceiverGetTokenOpts{})
	require.NoError(t, err)
	require.Nil(t, h.typ, "unset option must not be sent")

	typ := v221.TokenTypeAppUser
	_, err = client.GetToken(ctx, "NL", "TNM", "T1", v221.TokensReceiverGetTokenOpts{Type: &typ})
	require.NoError(t, err)
	require.NotNil(t, h.typ)
	require.Equal(t, v221.TokenTypeAppUser, *h.typ)
}
