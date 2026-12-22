package core_test

import (
	"net/url"
	"testing"
	"time"

	"github.com/shiv3/gocpi/core"
)

func TestParsePageReqDates(t *testing.T) {
	want := time.Date(2015, 6, 29, 20, 39, 9, 0, time.UTC)
	cases := []struct {
		in   string
		want time.Time
	}{
		{"2015-06-29T20:39:09Z", want},
		{"2015-06-29T20:39:09", want},
		{"2015-06-29T20:39:09.123", want.Add(123 * time.Millisecond)},
		{"2015-06-29T22:39:09+02:00", want},
	}
	for _, c := range cases {
		for _, key := range []string{"date_from", "date_to"} {
			pr, err := core.ParsePageReq(url.Values{key: {c.in}})
			if err != nil {
				t.Fatalf("%s=%q: %v", key, c.in, err)
			}
			got := pr.DateFrom
			if key == "date_to" {
				got = pr.DateTo
			}
			if got == nil || !got.Equal(c.want) || got.Location() != time.UTC {
				t.Errorf("%s=%q: got %v, want %v UTC", key, c.in, got, c.want)
			}
		}
	}
}

func TestParsePageReqInvalidDate(t *testing.T) {
	for _, key := range []string{"date_from", "date_to"} {
		if _, err := core.ParsePageReq(url.Values{key: {"yesterday"}}); err == nil {
			t.Errorf("%s: expected error", key)
		}
	}
}

func TestPageOptsQueryDates(t *testing.T) {
	from := time.Date(2015, 6, 29, 22, 39, 9, 0, time.FixedZone("x", 2*3600))
	to := time.Date(2015, 6, 30, 0, 0, 0, 500*int(time.Millisecond), time.UTC)
	q := core.PageOpts{DateFrom: &from, DateTo: &to}.Query()
	if got := q.Get("date_from"); got != "2015-06-29T20:39:09Z" {
		t.Errorf("date_from = %q", got)
	}
	if got := q.Get("date_to"); got != "2015-06-30T00:00:00.5Z" {
		t.Errorf("date_to = %q", got)
	}
	// Round trip through the server-side parser.
	pr, err := core.ParsePageReq(q)
	if err != nil || !pr.DateFrom.Equal(from) || !pr.DateTo.Equal(to) {
		t.Errorf("round trip: %v %v %v", pr, err, from)
	}
}
