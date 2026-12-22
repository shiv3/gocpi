package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shiv3/gocpi/core/status"
	"github.com/stretchr/testify/require"
)

type mapStore map[string]Party

func (m mapStore) Lookup(_ context.Context, token string) (Party, bool, error) {
	p, ok := m[token]
	return p, ok, nil
}

func partyPathServer(t *testing.T, calls *int, opts ...ServerOption) http.Handler {
	t.Helper()
	store := mapStore{
		"tok-a": {CountryCode: "NL", PartyID: "TNM", Roles: []string{"CPO"}, Identities: []PartyIdentity{{CountryCode: "NL", PartyID: "EMP"}, {CountryCode: "BE", PartyID: "ABC"}}},
	}
	opts = append([]ServerOption{WithTokenStore(store)}, opts...)
	srv := NewServer(opts...)
	ok := func(w http.ResponseWriter, _ *http.Request) {
		*calls++
		_ = WriteResponse(w, http.StatusOK, struct{}{}, status.Success, "")
	}
	srv.Mux().Handle(http.MethodPut, "/tokens/{country_code}/{party_id}/{uid}", ok)
	srv.Mux().Handle(http.MethodGet, "/locations", ok)
	srv.Mux().Handle(http.MethodGet, "/other/{country_code}/{uid}", ok)
	return srv.Handler()
}

func doReq(h http.Handler, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Token "+EncodeToken("tok-a"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPartyPathCheck(t *testing.T) {
	t.Run("other party is forbidden and handler not called", func(t *testing.T) {
		var calls int
		rec := doReq(partyPathServer(t, &calls), http.MethodPut, "/tokens/DE/BDO/uid1")
		require.Equal(t, http.StatusForbidden, rec.Code)
		var env struct {
			StatusCode int `json:"status_code"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
		require.Equal(t, int(status.InvalidParameters), env.StatusCode)
		require.Zero(t, calls)
	})
	t.Run("only one of the two differs", func(t *testing.T) {
		var calls int
		h := partyPathServer(t, &calls)
		require.Equal(t, http.StatusForbidden, doReq(h, http.MethodPut, "/tokens/NL/BDO/u").Code)
		require.Equal(t, http.StatusForbidden, doReq(h, http.MethodPut, "/tokens/DE/TNM/u").Code)
		require.Zero(t, calls)
	})
	t.Run("own path passes", func(t *testing.T) {
		var calls int
		rec := doReq(partyPathServer(t, &calls), http.MethodPut, "/tokens/NL/TNM/uid1")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, 1, calls)
	})
	t.Run("multi-role token may push under any identity but not a third", func(t *testing.T) {
		var calls int
		h := partyPathServer(t, &calls)
		require.Equal(t, http.StatusOK, doReq(h, http.MethodPut, "/tokens/NL/TNM/u").Code)
		require.Equal(t, http.StatusOK, doReq(h, http.MethodPut, "/tokens/nl/emp/u").Code)
		require.Equal(t, http.StatusOK, doReq(h, http.MethodPut, "/tokens/BE/ABC/u").Code)
		require.Equal(t, 3, calls)
		require.Equal(t, http.StatusForbidden, doReq(h, http.MethodPut, "/tokens/BE/TNM/u").Code)
		require.Equal(t, http.StatusForbidden, doReq(h, http.MethodPut, "/tokens/DE/BDO/u").Code)
		require.Equal(t, 3, calls)
	})
	t.Run("case-insensitive", func(t *testing.T) {
		var calls int
		rec := doReq(partyPathServer(t, &calls), http.MethodPut, "/tokens/nl/tnm/uid1")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, 1, calls)
	})
	t.Run("opt-out", func(t *testing.T) {
		var calls int
		rec := doReq(partyPathServer(t, &calls, WithoutPartyPathCheck()), http.MethodPut, "/tokens/DE/BDO/uid1")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, 1, calls)
	})
	t.Run("routes without both params are unaffected", func(t *testing.T) {
		var calls int
		h := partyPathServer(t, &calls)
		require.Equal(t, http.StatusOK, doReq(h, http.MethodGet, "/locations").Code)
		require.Equal(t, http.StatusOK, doReq(h, http.MethodGet, "/other/DE/x").Code)
		require.Equal(t, 2, calls)
	})
	t.Run("no token store: no check", func(t *testing.T) {
		var calls int
		srv := NewServer()
		srv.Mux().Handle(http.MethodPut, "/tokens/{country_code}/{party_id}/{uid}", func(w http.ResponseWriter, _ *http.Request) {
			calls++
			_ = WriteResponse(w, http.StatusOK, struct{}{}, status.Success, "")
		})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/tokens/DE/BDO/u", nil))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, 1, calls)
	})
}
