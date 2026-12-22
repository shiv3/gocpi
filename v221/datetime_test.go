package v221_test

import (
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/types"
	"github.com/shiv3/gocpi/v221"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var zoneSuffix = regexp.MustCompile(`(\d{2}:\d{2}:\d{2}(?:\.\d+)?)Z"`)

// dropZones rewrites every "...Z" timestamp in b to the zone-less form that
// OCPI permits ("a missing timezone designator implies UTC").
func dropZones(b []byte) []byte { return zoneSuffix.ReplaceAll(b, []byte(`$1"`)) }

// TestIssue11ZonelessDateTime is the reproduction from the bug report: a
// timestamp without a zone must decode (as UTC) instead of failing the whole object.
func TestIssue11ZonelessDateTime(t *testing.T) {
	var tok v221.Token
	require.NoError(t, json.Unmarshal([]byte(`{"last_updated":"2026-12-01T10:00:00"}`), &tok))
	assert.True(t, tok.LastUpdated.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)))

	out, err := json.Marshal(tok)
	require.NoError(t, err)
	assert.Contains(t, string(out), `"last_updated":"2026-12-01T10:00:00Z"`)
}

func TestDateTimeZonelessRoundTripWithSchema(t *testing.T) {
	start := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 500_000_000, time.UTC))
	cdrToken := v221.CdrToken{CountryCode: "NL", PartyID: "EXA", UID: "012345678", Type: v221.TokenTypeRfid, ContractID: "NL-EXA-C12345678-X"}
	periods := testPeriods(start)

	token := v221.Token{
		CountryCode: "NL", PartyID: "EXA", UID: "012345678", Type: v221.TokenTypeRfid,
		ContractID: "NL-EXA-C12345678-X", Issuer: "Example", Valid: true,
		Whitelist: v221.WhitelistTypeAllowed, LastUpdated: start,
	}
	session := v221.Session{
		CountryCode: "NL", PartyID: "EXA", ID: "session-1", StartDateTime: start,
		Kwh: n("18.25"), CDRToken: cdrToken, AuthMethod: v221.AuthMethodAuthRequest,
		LocationID: "loc-1", EVSEUID: "evse-1", ConnectorID: "1", Currency: "EUR",
		ChargingPeriods: periods, Status: v221.SessionStatusActive, LastUpdated: start,
	}
	cdr := v221.CDR{
		CountryCode: "NL", PartyID: "EXA", ID: "cdr-1",
		StartDateTime: start, EndDateTime: types.NewDateTime(start.Add(45 * time.Minute)),
		CDRToken: cdrToken, AuthMethod: v221.AuthMethodAuthRequest,
		CDRLocation: v221.CdrLocation{
			ID: "loc-1", Address: "Main Street 1", City: "Amsterdam", Country: "NLD",
			Coordinates: v221.GeoLocation{Latitude: "52.370216", Longitude: "4.895168"},
			EVSEUID:     "evse-1", EVSEID: "NL*EXA*E1", ConnectorID: "1",
			ConnectorStandard: v221.ConnectorTypeIec62196T2, ConnectorFormat: v221.ConnectorFormatSocket,
			ConnectorPowerType: v221.PowerTypeAc1Phase,
		},
		Currency: "EUR", ChargingPeriods: periods, TotalCost: v221.Price{ExclVAT: n("5.29")},
		TotalEnergy: n("18.25"), TotalTime: n("0.75"), LastUpdated: start,
	}

	check := func(t *testing.T, name string, in, out any) {
		t.Helper()
		b, err := json.Marshal(in)
		require.NoError(t, err)
		require.Contains(t, string(b), `.5Z"`)
		require.NoError(t, v221.ValidateJSON(name, b), "UTC form: %s", b)

		bare := dropZones(b)
		require.NotEqual(t, string(b), string(bare))
		// The JSON-Schema validator does not assert `format: date-time`, so
		// the zone-less form that the spec allows is accepted on input.
		require.NoError(t, v221.ValidateJSON(name, bare), "zone-less form: %s", bare)
		require.NoError(t, json.Unmarshal(bare, out))
		assert.Equal(t, in, derefAny(out))
		require.NoError(t, core.Validate(out))
	}
	check(t, "Token", token, &v221.Token{})
	check(t, "Session", session, &v221.Session{})
	check(t, "CDR", cdr, &v221.CDR{})
}

func derefAny(p any) any {
	switch v := p.(type) {
	case *v221.Token:
		return *v
	case *v221.Session:
		return *v
	case *v221.CDR:
		return *v
	}
	return p
}

func TestDateTimeOffsetIsConvertedToUTC(t *testing.T) {
	var tok v221.Token
	require.NoError(t, json.Unmarshal([]byte(`{"last_updated":"2026-12-01T19:00:00.1234+09:00"}`), &tok))
	b, err := json.Marshal(tok)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"last_updated":"2026-12-01T10:00:00.123Z"`)
}

func TestRequiredDateTimeStillValidated(t *testing.T) {
	assert.Error(t, core.Validate(v221.Token{CountryCode: "NL", PartyID: "EXA", UID: "1", Type: v221.TokenTypeRfid, ContractID: "c", Issuer: "i", Whitelist: v221.WhitelistTypeAllowed}))
}
