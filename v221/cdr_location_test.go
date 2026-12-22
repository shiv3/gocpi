package v221_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/shiv3/gocpi/v221"
	"github.com/stretchr/testify/require"
)

type cdrReceiver struct {
	location string
	err      *status.Error
	got      []v221.CDR
}

func (h *cdrReceiver) PostCdr(_ context.Context, body v221.CDR) (string, *status.Error) {
	h.got = append(h.got, body)
	return h.location, h.err
}

func (h *cdrReceiver) GetCdr(context.Context, string) (v221.CDR, *status.Error) {
	return v221.CDR{}, status.GenericServer("unused")
}

func TestPostCdrAnswers201WithLocation(t *testing.T) {
	h := &cdrReceiver{location: "https://emsp.example/ocpi/2.2.1/cdrs/CDR-1"}
	srv := core.NewServer()
	v221.RegisterCdrsReceiver(srv.Mux(), "/cdrs", h)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Raw request: the wire answer is 201 with the Location header.
	raw, err := http.Post(ts.URL+"/cdrs", "application/json", bytes.NewReader([]byte(`{"id":"CDR-1"}`)))
	require.NoError(t, err)
	_ = raw.Body.Close()
	require.Equal(t, http.StatusCreated, raw.StatusCode)
	require.Equal(t, h.location, raw.Header.Get("Location"))

	// The generated client returns the header value.
	client := v221.NewCdrsReceiverClient(core.NewClient(), ts.URL+"/cdrs")
	loc, err := client.PostCdr(context.Background(), v221.CDR{ID: "CDR-2"})
	require.NoError(t, err)
	require.Equal(t, h.location, loc)
	require.Equal(t, "CDR-2", h.got[1].ID)
}

func TestPostCdrEmptyLocationIsServerError(t *testing.T) {
	h := &cdrReceiver{}
	srv := core.NewServer()
	v221.RegisterCdrsReceiver(srv.Mux(), "/cdrs", h)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	client := v221.NewCdrsReceiverClient(core.NewClient(), ts.URL+"/cdrs")
	loc, err := client.PostCdr(context.Background(), v221.CDR{ID: "CDR-1"})
	require.Empty(t, loc)
	var se *status.Error
	require.ErrorAs(t, err, &se)
	require.Equal(t, status.GenericServerError, se.Code)
	require.Equal(t, http.StatusInternalServerError, se.HTTPStatus)
}

func TestPostCdrHandlerErrorStillMapped(t *testing.T) {
	h := &cdrReceiver{err: status.GenericClient("duplicate")}
	srv := core.NewServer()
	v221.RegisterCdrsReceiver(srv.Mux(), "/cdrs", h)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	body, _ := json.Marshal(v221.CDR{ID: "x"})
	resp, err := http.Post(ts.URL+"/cdrs", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.Empty(t, resp.Header.Get("Location"))
}

// A peer that answers 201 without Location (non-compliant) is not an error for
// the client; the location is just empty.
func TestPostCdrClientToleratesMissingLocation(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = core.WriteResponse(w, http.StatusCreated, struct{}{}, status.Success, "")
	}))
	defer ts.Close()
	client := v221.NewCdrsReceiverClient(core.NewClient(), ts.URL)
	loc, err := client.PostCdr(context.Background(), v221.CDR{ID: "x"})
	require.NoError(t, err)
	require.Empty(t, loc)
}
