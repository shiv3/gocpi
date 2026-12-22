package v230_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shiv3/gocpi/core/types"
	"github.com/shiv3/gocpi/v230"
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

	require.NoError(t, v230.ValidateJSON(schemaType, b), "payload: %s", b)

	var out T
	require.NoError(t, json.Unmarshal(b, &out))
	assert.Equal(t, in, out)
}

func n(s string) types.Number { return types.RequireNumber(s) }

func ptr[T any](v T) *T { return &v }

func TestPriceMarshalsNumbers(t *testing.T) {
	roundTrip(t, "Price", v230.Price{BeforeTaxes: n("8.4")}, []any{"before_taxes"})
	roundTrip(t, "Price", v230.Price{
		BeforeTaxes: n("8.4"),
		Taxes:       []v230.TaxAmount{{Name: "VAT", Percentage: ptr(n("21")), Amount: n("1.764")}},
	}, []any{"before_taxes"}, []any{"taxes", 0, "percentage"}, []any{"taxes", 0, "amount"})
	roundTrip(t, "PriceLimit", v230.PriceLimit{BeforeTaxes: n("1"), AfterTaxes: ptr(n("1.21"))},
		[]any{"before_taxes"}, []any{"after_taxes"})
}

func TestPriceComponentMarshalsNumbers(t *testing.T) {
	roundTrip(t, "PriceComponent", v230.PriceComponent{
		Type: v230.TariffDimensionTypeEnergy, Price: n("0.2899"), StepSize: 1,
	}, []any{"price"})
	roundTrip(t, "PriceComponent", v230.PriceComponent{
		Type: v230.TariffDimensionTypeTime, Price: n("2.5"), VAT: ptr(n("21")), StepSize: 60,
	}, []any{"price"}, []any{"vat"})
}

func TestCdrDimensionMarshalsNumbers(t *testing.T) {
	roundTrip(t, "CdrDimension", v230.CdrDimension{Type: v230.CdrDimensionTypeEnergy, Volume: n("23.417")}, []any{"volume"})
	roundTrip(t, "CdrDimension", v230.CdrDimension{Type: v230.CdrDimensionTypeTime, Volume: n("0.5")}, []any{"volume"})
}

func TestChargingProfilePeriodMarshalsNumbers(t *testing.T) {
	roundTrip(t, "ChargingProfilePeriod", v230.ChargingProfilePeriod{StartPeriod: 0, Limit: n("11.04")}, []any{"limit"})
	roundTrip(t, "ChargingProfile", v230.ChargingProfile{
		ChargingRateUnit: v230.ChargingRateUnitA,
		MinChargingRate:  ptr(n("1.4")),
		ChargingProfilePeriod: []v230.ChargingProfilePeriod{
			{StartPeriod: 0, Limit: n("22")},
			{StartPeriod: 1800, Limit: n("7.4")},
		},
	}, []any{"min_charging_rate"}, []any{"charging_profile_period", 0, "limit"}, []any{"charging_profile_period", 1, "limit"})
}

func TestTariffMarshalsNumbers(t *testing.T) {
	last := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC))
	roundTrip(t, "Tariff", v230.Tariff{
		CountryCode: "NL", PartyID: "EXA", ID: "tariff-1", Currency: "EUR",
		MinPrice:           &v230.PriceLimit{BeforeTaxes: n("1"), AfterTaxes: ptr(n("1.21"))},
		PreauthorizeAmount: ptr(n("25")), TaxIncluded: v230.TaxIncludedNo,
		Elements: []v230.TariffElement{{
			PriceComponents: []v230.PriceComponent{
				{Type: v230.TariffDimensionTypeEnergy, Price: n("0.3"), VAT: ptr(n("21")), StepSize: 1},
				{Type: v230.TariffDimensionTypeParkingTime, Price: n("0.0125"), StepSize: 300},
			},
			Restrictions: &v230.TariffRestrictions{
				MinKwh: ptr(n("1.5")), MaxKwh: ptr(n("100")),
				MinCurrent: ptr(n("6")), MaxCurrent: ptr(n("32")),
				MinPower: ptr(n("3.7")), MaxPower: ptr(n("22")),
			},
		}},
		LastUpdated: last,
	},
		[]any{"min_price", "before_taxes"}, []any{"min_price", "after_taxes"}, []any{"preauthorize_amount"},
		[]any{"elements", 0, "price_components", 0, "price"}, []any{"elements", 0, "price_components", 0, "vat"},
		[]any{"elements", 0, "restrictions", "min_kwh"}, []any{"elements", 0, "restrictions", "max_power"},
	)
}

func testPeriods(start types.DateTime) []v230.ChargingPeriod {
	return []v230.ChargingPeriod{{
		StartDateTime: start,
		Dimensions: []v230.CdrDimension{
			{Type: v230.CdrDimensionTypeEnergy, Volume: n("18.25")},
			{Type: v230.CdrDimensionTypeTime, Volume: n("0.75")},
		},
	}}
}

func TestSessionMarshalsNumbers(t *testing.T) {
	start := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC))
	session := v230.Session{
		CountryCode: "NL", PartyID: "EXA", ID: "session-1", StartDateTime: start,
		Kwh:        n("18.25"),
		CDRToken:   v230.CdrToken{CountryCode: "NL", PartyID: "EXA", UID: "012345678", Type: v230.TokenTypeRfid, ContractID: "NL-EXA-C12345678-X"},
		AuthMethod: v230.AuthMethodAuthRequest,
		LocationID: "loc-1", EVSEUID: "evse-1", ConnectorID: "1",
		Currency:        "EUR",
		ChargingPeriods: testPeriods(start),
		TotalCost:       &v230.Price{BeforeTaxes: n("5.29"), Taxes: []v230.TaxAmount{{Name: "VAT", Amount: n("1.11")}}},
		Status:          v230.SessionStatusActive,
		LastUpdated:     start,
	}
	roundTrip(t, "Session", session,
		[]any{"kwh"}, []any{"total_cost", "before_taxes"}, []any{"total_cost", "taxes", 0, "amount"},
		[]any{"charging_periods", 0, "dimensions", 0, "volume"})

	patch := v230.SessionPatch{Kwh: types.Some(n("19.5")), LastUpdated: start}
	roundTrip(t, "SessionPatch", patch, []any{"kwh"})
}

func TestChargingPreferencesMarshalsNumbers(t *testing.T) {
	roundTrip(t, "ChargingPreferences", v230.ChargingPreferences{
		ProfileType: v230.ProfileTypeFast,
		EnergyNeed:  ptr(n("35.5")),
	}, []any{"energy_need"})
}

func TestCDRMarshalsNumbers(t *testing.T) {
	start := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC))
	cdr := v230.CDR{
		CountryCode: "NL", PartyID: "EXA", ID: "cdr-1",
		StartDateTime: start, EndDateTime: types.NewDateTime(start.Add(45 * time.Minute)),
		CDRToken:   v230.CdrToken{CountryCode: "NL", PartyID: "EXA", UID: "012345678", Type: v230.TokenTypeRfid, ContractID: "NL-EXA-C12345678-X"},
		AuthMethod: v230.AuthMethodAuthRequest,
		CDRLocation: v230.CdrLocation{
			ID: "loc-1", Address: "Main Street 1", City: "Amsterdam", Country: "NLD",
			Coordinates: v230.GeoLocation{Latitude: "52.370216", Longitude: "4.895168"},
			EVSEUID:     "evse-1", EVSEID: "NL*EXA*E1", ConnectorID: "1",
			ConnectorStandard: v230.ConnectorTypeIec62196T2, ConnectorFormat: v230.ConnectorFormatSocket,
			ConnectorPowerType: v230.PowerTypeAc1Phase,
		},
		Currency:         "EUR",
		ChargingPeriods:  testPeriods(start),
		TotalCost:        v230.Price{BeforeTaxes: n("5.29"), Taxes: []v230.TaxAmount{{Name: "VAT", Percentage: ptr(n("21")), Amount: n("1.11")}}},
		TotalEnergy:      n("18.25"),
		TotalEnergyCost:  &v230.Price{BeforeTaxes: n("5.29")},
		TotalTime:        n("0.75"),
		TotalParkingTime: ptr(n("0.1")),
		LastUpdated:      start,
	}
	roundTrip(t, "CDR", cdr,
		[]any{"total_cost", "before_taxes"}, []any{"total_cost", "taxes", 0, "amount"},
		[]any{"total_energy"}, []any{"total_time"}, []any{"total_parking_time"},
		[]any{"total_energy_cost", "before_taxes"},
		[]any{"charging_periods", 0, "dimensions", 1, "volume"})
}

func TestNumberDecodesQuotedAndBareNumbers(t *testing.T) {
	var p v230.PriceLimit
	require.NoError(t, json.Unmarshal([]byte(`{"before_taxes":"1.5","after_taxes":1.815}`), &p))
	assert.Equal(t, n("1.5"), p.BeforeTaxes)
	require.NotNil(t, p.AfterTaxes)
	assert.Equal(t, n("1.815"), *p.AfterTaxes)

	require.NoError(t, json.Unmarshal([]byte(`{"before_taxes":2,"after_taxes":null}`), &p))
	assert.Nil(t, p.AfterTaxes)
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

func TestV230OnlyNumberFieldsMarshalNumbers(t *testing.T) {
	start := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC))
	roundTrip(t, "Timeslot", v230.Timeslot{
		StartDateTime: start, EndDateTime: types.NewDateTime(start.Add(time.Hour)),
		MinPower: ptr(n("3.7")), MaxPower: ptr(n("11")),
	}, []any{"min_power"}, []any{"max_power"})
	roundTrip(t, "EnergySource", v230.EnergySource{Source: v230.EnergySourceCategorySolar, Percentage: n("62.5")}, []any{"percentage"})
	roundTrip(t, "EnvironmentalImpact", v230.EnvironmentalImpact{Category: v230.EnvironmentalImpactCategoryCarbonDioxide, Amount: n("0.045")}, []any{"amount"})
	roundTrip(t, "Policy", v230.Policy{ReservationRequired: true, AdHoc: ptr(n("15"))}, []any{"ad_hoc"})
}
