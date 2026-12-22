package v221_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/shiv3/gocpi/core/types"
	"github.com/shiv3/gocpi/v221"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocationPatchDistinguishesNullFromUnset(t *testing.T) {
	const lu = `"last_updated":"2026-12-01T10:00:00Z"`
	var unset, null, val v221.LocationPatch
	require.NoError(t, json.Unmarshal([]byte(`{`+lu+`}`), &unset))
	require.NoError(t, json.Unmarshal([]byte(`{"name":null,`+lu+`}`), &null))
	require.NoError(t, json.Unmarshal([]byte(`{"name":"x",`+lu+`}`), &val))

	assert.False(t, unset.Name.IsSet())
	assert.True(t, null.Name.IsNull())
	name, ok := val.Name.Get()
	assert.True(t, ok)
	assert.Equal(t, "x", name)

	for _, in := range []string{`{` + lu + `}`, `{"name":null,` + lu + `}`, `{"name":"x",` + lu + `}`} {
		require.NoError(t, v221.ValidateJSON("LocationPatch", []byte(in)), in)
	}
	// Required fields are still required, and null is only allowed on optional ones.
	assert.Error(t, v221.ValidateJSON("LocationPatch", []byte(`{"name":null}`)))
	assert.Error(t, v221.ValidateJSON("LocationPatch", []byte(`{"name":null,"last_updated":null}`)))
	assert.Error(t, v221.ValidateJSON("LocationPatch", []byte(`{"name":5,`+lu+`}`)))
}

func TestSessionPatchClearsEndDateTime(t *testing.T) {
	now := types.RequireDateTime("2026-12-01T10:00:00")
	b, err := json.Marshal(v221.SessionPatch{EndDateTime: types.Null[types.DateTime](), LastUpdated: now})
	require.NoError(t, err)
	assert.JSONEq(t, `{"end_date_time":null,"last_updated":"2026-12-01T10:00:00Z"}`, string(b))
	require.NoError(t, v221.ValidateJSON("SessionPatch", b))

	b, err = json.Marshal(v221.SessionPatch{LastUpdated: now})
	require.NoError(t, err)
	assert.JSONEq(t, `{"last_updated":"2026-12-01T10:00:00Z"}`, string(b))
}

func TestPatchValidateTagsApplyToInnerValue(t *testing.T) {
	lu := types.RequireDateTime("2026-12-01T10:00:00")
	ok := v221.LocationPatch{Name: types.Some("Main"), LastUpdated: lu}
	require.NoError(t, core.Validate(ok))
	require.NoError(t, core.Validate(v221.LocationPatch{LastUpdated: lu}), "unset is not validated")
	require.NoError(t, core.Validate(v221.LocationPatch{Name: types.Null[string](), LastUpdated: lu}), "null is not validated")

	tooLong := v221.LocationPatch{Name: types.Some(strings.Repeat("x", 256)), LastUpdated: lu}
	assert.Error(t, core.Validate(tooLong), "max=255 must still be enforced")
	assert.Error(t, core.Validate(v221.LocationPatch{Country: types.Some("NL"), LastUpdated: lu}), "len=3 must still be enforced")
	assert.Error(t, core.Validate(v221.LocationPatch{Name: types.Some("x")}), "required last_updated")

	// Nested structs inside a Nullable are validated too.
	bad := v221.SessionPatch{CDRToken: types.Some(v221.CdrToken{}), LastUpdated: lu}
	assert.Error(t, core.Validate(bad))

	// Same through JSON decoding, as a handler would do.
	var p v221.LocationPatch
	body := `{"name":"` + strings.Repeat("x", 256) + `","last_updated":"2026-12-01T10:00:00"}`
	require.NoError(t, json.Unmarshal([]byte(body), &p))
	assert.Error(t, core.Validate(p))
}

type patchHandler struct {
	v221.LocationsReceiverHandler
	got chan v221.LocationPatch
}

func (h patchHandler) PatchLocation(_ context.Context, _, _, _ string, body v221.LocationPatch) *status.Error {
	h.got <- body
	return nil
}

func TestClientPatchSendsNullAndHandlerSeesIt(t *testing.T) {
	var raw []byte
	capture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status_code":1000,"timestamp":"2026-12-01T10:00:00Z"}`)
	}))
	defer capture.Close()

	patch := v221.LocationPatch{Name: types.Null[string](), City: types.Some("Amsterdam"), LastUpdated: types.RequireDateTime("2026-12-01T10:00:00")}
	c := v221.NewLocationsReceiverClient(core.NewClient(), capture.URL)
	require.NoError(t, c.PatchLocation(context.Background(), "NL", "EXA", "loc-1", patch))
	assert.JSONEq(t, `{"name":null,"city":"Amsterdam","last_updated":"2026-12-01T10:00:00Z"}`, string(raw))

	// A receiver built with the generated handler decodes the null back.
	got := make(chan v221.LocationPatch, 1)
	srv := core.NewServer()
	v221.RegisterLocationsReceiver(srv.Mux(), "/ocpi/2.2.1/locations", patchHandler{got: got})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	req, err := http.NewRequest(http.MethodPatch, ts.URL+"/ocpi/2.2.1/locations/NL/EXA/loc-1", strings.NewReader(string(raw)))
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	select {
	case p := <-got:
		assert.True(t, p.Name.IsNull())
		city, _ := p.City.Get()
		assert.Equal(t, "Amsterdam", city)
		assert.False(t, p.State.IsSet())
	default:
		t.Fatalf("handler not called, status %d", resp.StatusCode)
	}
}
