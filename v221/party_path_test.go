package v221

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/stretchr/testify/require"
)

type countingTokens struct{ puts int }

func (*countingTokens) GetToken(context.Context, string, string, string, TokensReceiverGetTokenOpts) (Token, *status.Error) {
	return Token{}, nil
}
func (*countingTokens) PatchToken(context.Context, string, string, string, TokenPatch, TokensReceiverPatchTokenOpts) *status.Error {
	return nil
}

func (c *countingTokens) PutToken(context.Context, string, string, string, Token, TokensReceiverPutTokenOpts) *status.Error {
	c.puts++
	return nil
}

type oneParty struct{}

func (oneParty) Lookup(context.Context, string) (core.Party, bool, error) {
	return core.Party{CountryCode: "NL", PartyID: "TNM"}, true, nil
}

// Generated receiver routes are covered without any per-handler code.
func TestGeneratedReceiverEnforcesPartyPath(t *testing.T) {
	h := &countingTokens{}
	srv := core.NewServer(core.WithTokenStore(oneParty{}))
	RegisterTokensReceiver(srv.Mux(), "/tokens", h)

	put := func(path string) int {
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Token "+core.EncodeToken("x"))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	require.Equal(t, http.StatusForbidden, put("/tokens/DE/BDO/uid"))
	require.Zero(t, h.puts)
	require.Equal(t, http.StatusOK, put("/tokens/NL/TNM/uid"))
	require.Equal(t, 1, h.puts)
}
