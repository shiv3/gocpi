package v230_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/shiv3/gocpi/core/types"
	"github.com/shiv3/gocpi/v230"
	"github.com/stretchr/testify/require"
)

type bookingLocs struct {
	v230.BookingsSenderHandler
	got v230.BookingsSenderGetBookingLocationsOpts
}

func (h *bookingLocs) GetBookingLocations(_ context.Context, _ core.PageReq, opts v230.BookingsSenderGetBookingLocationsOpts) (core.Page[v230.BookingLocation], *status.Error) {
	h.got = opts
	return core.Page[v230.BookingLocation]{}, nil
}

// date-time query parameters use types.DateTime: zone-less values are UTC and
// offsets are converted to UTC, exactly as in JSON bodies.
func TestBookingsDateTimeQueryParams(t *testing.T) {
	h := &bookingLocs{}
	srv := core.NewServer()
	v230.RegisterBookingsSender(srv.Mux(), "/bookings", h)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/bookings/booking_locations?timeslot_from=2026-01-02T03:04:05&timeslot_to=2026-01-02T12:04:05%2B09:00")
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NotNil(t, h.got.TimeslotFrom)
	require.Equal(t, types.RequireDateTime("2026-01-02T03:04:05Z"), *h.got.TimeslotFrom)
	require.Equal(t, types.RequireDateTime("2026-01-02T03:04:05Z"), *h.got.TimeslotTo)

	resp, err = http.Get(ts.URL + "/bookings/booking_locations?timeslot_from=garbage")
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// The client sends UTC with a trailing Z.
	from := types.RequireDateTime("2026-03-04T05:06:07Z")
	_, err = v230.NewBookingsSenderClient(core.NewClient(), ts.URL+"/bookings").GetBookingLocations(context.Background(), core.PageOpts{}, v230.BookingsSenderGetBookingLocationsOpts{TimeslotFrom: &from})
	require.NoError(t, err)
	require.Equal(t, from, *h.got.TimeslotFrom)
	require.Nil(t, h.got.TimeslotTo)
}
