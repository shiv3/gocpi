package v211_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shiv3/gocpi/core/types"
	"github.com/shiv3/gocpi/v211"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// numberAt walks a decoded JSON document along path and returns the value.
func numberAt(t *testing.T, doc any, path ...any) any {
	t.Helper()
	cur := doc
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := cur.(map[string]any)
			require.True(t, ok, "expected object at %v", k)
			cur, ok = m[k]
			require.True(t, ok, "missing key %q", k)
		case int:
			a, ok := cur.([]any)
			require.True(t, ok, "expected array at %d", k)
			require.Less(t, k, len(a))
			cur = a[k]
		}
	}
	return cur
}

// roundTrip marshals in, validates it against the embedded schema, checks that
// every listed path is a JSON number (not a string) and that decoding yields a
// value equal to in.
func roundTrip[T any](t *testing.T, schemaType string, in T, numberPaths ...[]any) {
	t.Helper()
	b, err := json.Marshal(in)
	require.NoError(t, err)

	var doc any
	require.NoError(t, json.Unmarshal(b, &doc))
	for _, p := range numberPaths {
		assert.IsType(t, float64(0), numberAt(t, doc, p...), "path %v in %s", p, b)
	}

	require.NoError(t, v211.ValidateJSON(schemaType, b), "payload: %s", b)

	var out T
	require.NoError(t, json.Unmarshal(b, &out))
	assert.Equal(t, in, out)
}

func n(s string) types.Number { return types.RequireNumber(s) }

func ptr[T any](v T) *T { return &v }

func TestPriceMarshalsNumbers(t *testing.T) {
	roundTrip(t, "Price", v211.Price{ExclVAT: n("8.4")}, []any{"excl_vat"})
	roundTrip(t, "Price", v211.Price{ExclVAT: n("8.4"), InclVAT: ptr(n("10.164"))},
		[]any{"excl_vat"}, []any{"incl_vat"})
}

func TestPriceComponentMarshalsNumbers(t *testing.T) {
	roundTrip(t, "PriceComponent", v211.PriceComponent{
		Type: v211.TariffDimensionTypeEnergy, Price: n("0.2899"), StepSize: 1,
	}, []any{"price"})
	roundTrip(t, "PriceComponent", v211.PriceComponent{
		Type: v211.TariffDimensionTypeTime, Price: n("2.5"), VAT: ptr(n("21")), StepSize: 60,
	}, []any{"price"}, []any{"vat"})
}

func TestCdrDimensionMarshalsNumbers(t *testing.T) {
	roundTrip(t, "CdrDimension", v211.CdrDimension{Type: v211.CdrDimensionTypeEnergy, Volume: n("23.417")}, []any{"volume"})
	roundTrip(t, "CdrDimension", v211.CdrDimension{Type: v211.CdrDimensionTypeTime, Volume: n("0.5")}, []any{"volume"})
}

func TestTariffMarshalsNumbers(t *testing.T) {
	last := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC))
	roundTrip(t, "Tariff", v211.Tariff{
		CountryCode: "NL", PartyID: "EXA", ID: "tariff-1", Currency: "EUR",
		MinPrice: &v211.Price{ExclVAT: n("1"), InclVAT: ptr(n("1.21"))},
		Elements: []v211.TariffElement{{
			PriceComponents: []v211.PriceComponent{
				{Type: v211.TariffDimensionTypeEnergy, Price: n("0.3"), VAT: ptr(n("21")), StepSize: 1},
				{Type: v211.TariffDimensionTypeParkingTime, Price: n("0.0125"), StepSize: 300},
			},
			Restrictions: &v211.TariffRestrictions{
				MinKwh: ptr(n("1.5")), MaxKwh: ptr(n("100")),
				MinCurrent: ptr(n("6")), MaxCurrent: ptr(n("32")),
				MinPower: ptr(n("3.7")), MaxPower: ptr(n("22")),
			},
		}},
		LastUpdated: last,
	},
		[]any{"min_price", "excl_vat"}, []any{"min_price", "incl_vat"},
		[]any{"elements", 0, "price_components", 0, "price"}, []any{"elements", 0, "price_components", 0, "vat"},
		[]any{"elements", 0, "restrictions", "min_kwh"}, []any{"elements", 0, "restrictions", "max_power"},
	)
}

func testPeriods(start types.DateTime) []v211.ChargingPeriod {
	return []v211.ChargingPeriod{{
		StartDateTime: start,
		Dimensions: []v211.CdrDimension{
			{Type: v211.CdrDimensionTypeEnergy, Volume: n("18.25")},
			{Type: v211.CdrDimensionTypeTime, Volume: n("0.75")},
		},
	}}
}

func TestSessionMarshalsNumbers(t *testing.T) {
	start := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC))
	session := v211.Session{
		CountryCode: "NL", PartyID: "EXA", ID: "session-1", StartDateTime: start,
		Kwh:        n("18.25"),
		CDRToken:   v211.CdrToken{CountryCode: "NL", PartyID: "EXA", UID: "012345678", Type: v211.TokenTypeRfid, ContractID: "NL-EXA-C12345678-X"},
		AuthMethod: v211.AuthMethodAuthRequest,
		LocationID: "loc-1", EVSEUID: "evse-1", ConnectorID: "1",
		Currency:        "EUR",
		ChargingPeriods: testPeriods(start),
		TotalCost:       &v211.Price{ExclVAT: n("5.29"), InclVAT: ptr(n("6.4"))},
		Status:          v211.SessionStatusActive,
		LastUpdated:     start,
	}
	roundTrip(t, "Session", session,
		[]any{"kwh"}, []any{"total_cost", "excl_vat"}, []any{"total_cost", "incl_vat"},
		[]any{"charging_periods", 0, "dimensions", 0, "volume"})

	patch := v211.SessionPatch{Kwh: types.Some(n("19.5")), LastUpdated: start}
	roundTrip(t, "SessionPatch", patch, []any{"kwh"})
}

func TestCDRMarshalsNumbers(t *testing.T) {
	start := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC))
	cdr := v211.CDR{
		CountryCode: "NL", PartyID: "EXA", ID: "cdr-1",
		StartDateTime: start, EndDateTime: types.NewDateTime(start.Add(45 * time.Minute)),
		CDRToken:   v211.CdrToken{CountryCode: "NL", PartyID: "EXA", UID: "012345678", Type: v211.TokenTypeRfid, ContractID: "NL-EXA-C12345678-X"},
		AuthMethod: v211.AuthMethodAuthRequest,
		CDRLocation: v211.CdrLocation{
			ID: "loc-1", Address: "Main Street 1", City: "Amsterdam", Country: "NLD",
			Coordinates: v211.GeoLocation{Latitude: "52.370216", Longitude: "4.895168"},
			EVSEUID:     "evse-1", EVSEID: "NL*EXA*E1", ConnectorID: "1",
			ConnectorStandard: v211.ConnectorTypeIec62196T2, ConnectorFormat: v211.ConnectorFormatSocket,
			ConnectorPowerType: v211.PowerTypeAc1Phase,
		},
		Currency:         "EUR",
		ChargingPeriods:  testPeriods(start),
		TotalCost:        v211.Price{ExclVAT: n("5.29"), InclVAT: ptr(n("6.4"))},
		TotalEnergy:      n("18.25"),
		TotalEnergyCost:  &v211.Price{ExclVAT: n("5.29")},
		TotalTime:        n("0.75"),
		TotalParkingTime: ptr(n("0.1")),
		LastUpdated:      start,
	}
	roundTrip(t, "CDR", cdr,
		[]any{"total_cost", "excl_vat"}, []any{"total_cost", "incl_vat"},
		[]any{"total_energy"}, []any{"total_time"}, []any{"total_parking_time"},
		[]any{"total_energy_cost", "excl_vat"},
		[]any{"charging_periods", 0, "dimensions", 1, "volume"})
}

func TestNumberDecodesQuotedAndBareNumbers(t *testing.T) {
	var p v211.Price
	require.NoError(t, json.Unmarshal([]byte(`{"excl_vat":"1.5","incl_vat":1.815}`), &p))
	assert.Equal(t, n("1.5"), p.ExclVAT)
	require.NotNil(t, p.InclVAT)
	assert.Equal(t, n("1.815"), *p.InclVAT)

	require.NoError(t, json.Unmarshal([]byte(`{"excl_vat":2,"incl_vat":null}`), &p))
	assert.Nil(t, p.InclVAT)
}

// TestNoGeneratedFieldUsesBareDecimal guards the type mapping: a bare
// decimal.Decimal field would marshal as a quoted JSON string.
func TestNoGeneratedFieldUsesBareDecimal(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	checked := 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		if !strings.HasPrefix(string(src), "// Code generated") {
			continue
		}
		checked++
		assert.NotContains(t, string(src), "decimal.Decimal", f)
	}
	assert.NotZero(t, checked)
}
