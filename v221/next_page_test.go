package v221_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/shiv3/gocpi/v221"
	"github.com/stretchr/testify/require"
)

// pagedSender serves two pages of locations; next is the NextURL it announces
// on page one.
type pagedSender struct{ next string }

func (s *pagedSender) GetLocations(_ context.Context, req core.PageReq) (core.Page[v221.Location], *status.Error) {
	if req.Offset == 0 {
		return core.Page[v221.Location]{Items: []v221.Location{{ID: "L1"}}, TotalCount: 2, NextURL: s.next}, nil
	}
	return core.Page[v221.Location]{Items: []v221.Location{{ID: "L2"}}, TotalCount: 2}, nil
}

func (s *pagedSender) GetLocation(context.Context, string) (v221.Location, *status.Error) {
	return v221.Location{}, status.GenericServer("unused")
}

func (s *pagedSender) GetEvse(context.Context, string, string) (v221.EVSE, *status.Error) {
	return v221.EVSE{}, status.GenericServer("unused")
}

func (s *pagedSender) GetConnector(context.Context, string, string, string) (v221.Connector, *status.Error) {
	return v221.Connector{}, status.GenericServer("unused")
}

func TestGetNextRejectsForeignOriginAndLeaksNothing(t *testing.T) {
	var evilHits atomic.Int32
	var evilAuth atomic.Value
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHits.Add(1)
		evilAuth.Store(r.Header.Get("Authorization"))
		_ = core.WriteResponse(w, http.StatusOK, []v221.Location{}, status.Success, "")
	}))
	defer evil.Close()

	sender := &pagedSender{}
	srv := core.NewServer()
	v221.RegisterLocationsSender(srv.Mux(), "/ocpi/2.2.1/locations", sender)
	good := httptest.NewServer(srv.Handler())
	defer good.Close()

	client := v221.NewLocationsSenderClient(core.NewClient(core.WithToken("secret-token")), good.URL+"/ocpi/2.2.1/locations")
	ctx := context.Background()

	// The peer announces a next page on another host.
	sender.next = evil.URL + "/steal"
	page, err := client.GetLocations(ctx, core.PageOpts{})
	require.NoError(t, err)
	require.Equal(t, evil.URL+"/steal", page.NextURL, "the header is parsed as sent; the guard is in GetLocationsNext")

	_, err = client.GetLocationsNext(ctx, page.NextURL)
	require.Error(t, err)
	require.Zero(t, evilHits.Load(), "no request may reach the foreign origin")
	require.Nil(t, evilAuth.Load(), "the token must not leak")

	// Same host, other port is a different origin as well (another httptest server is one).
	_, err = client.GetLocationsNext(ctx, "http://"+evil.Listener.Addr().String()+"/x")
	require.Error(t, err)
	require.Zero(t, evilHits.Load())

	// Legitimate absolute and relative next links are followed with the token.
	sender.next = good.URL + "/ocpi/2.2.1/locations?offset=1"
	page, err = client.GetLocations(ctx, core.PageOpts{})
	require.NoError(t, err)
	next, err := client.GetLocationsNext(ctx, page.NextURL)
	require.NoError(t, err)
	require.Equal(t, "L2", next.Items[0].ID)

	next, err = client.GetLocationsNext(ctx, "/ocpi/2.2.1/locations?offset=1")
	require.NoError(t, err)
	require.Equal(t, "L2", next.Items[0].ID)
}
