package v221

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/stretchr/testify/require"
)

type noDataTokensHandler struct{}

func (noDataTokensHandler) GetToken(context.Context, string, string, string, TokensReceiverGetTokenOpts) (Token, *status.Error) {
	return Token{}, nil
}
func (noDataTokensHandler) PutToken(context.Context, string, string, string, Token, TokensReceiverPutTokenOpts) *status.Error {
	return nil
}
func (noDataTokensHandler) PatchToken(context.Context, string, string, string, TokenPatch, TokensReceiverPatchTokenOpts) *status.Error {
	return nil
}

// A receiver PUT has no response payload, so the envelope must not carry data.
func TestGeneratedPutResponseHasNoDataKey(t *testing.T) {
	srv := core.NewServer()
	RegisterTokensReceiver(srv.Mux(), "/tokens", noDataTokensHandler{})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/tokens/NL/TNM/abc", strings.NewReader(`{}`))
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	require.NotContains(t, raw, "data")
	require.JSONEq(t, "1000", string(raw["status_code"]))
}

type emptyListHandler struct{}

func (emptyListHandler) GetTokens(context.Context, core.PageReq) (core.Page[Token], *status.Error) {
	return core.Page[Token]{}, nil // nil Items
}

// A list endpoint with no results must still answer "data":[].
func TestGeneratedListEmptyKeepsDataArray(t *testing.T) {
	srv := core.NewServer()
	RegisterTokensSender(srv.Mux(), "/tokens", emptyListHandler{})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tokens", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	require.JSONEq(t, "[]", string(raw["data"]))
}

func (emptyListHandler) PostAuthorize(context.Context, string, LocationReferences, TokensSenderPostAuthorizeOpts) (AuthorizationInfo, *status.Error) {
	return AuthorizationInfo{}, nil
}
