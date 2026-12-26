package pricing

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerifyMatchAndMismatch(t *testing.T) {
	d := decimal.RequireFromString
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }
	mp := func(s string) *Money { return &Money{BeforeTaxes: d(s)} }

	in := Input{
		Embedded: EmbeddedTotals{
			TotalCost:       mp("6.00"),
			TotalEnergyCost: mp("3.00"),
			TotalEnergy:     dp("10"),
			TotalTime:       dp("1"),
		},
		Periods: []Period{{Energy: dp("10"), Time: dp("1")}},
	}
	rep := Report{
		TotalCost:       Money{BeforeTaxes: d("6.00")},
		TotalEnergyCost: Money{BeforeTaxes: d("3.00")},
	}

	v := Verify(in, rep, Options{})
	assert.Equal(t, StatusOK, v.Status)
	assert.Len(t, v.Mismatches, 0)
	assert.Len(t, v.Warnings, 0)

	in.Embedded.TotalCost = mp("7.00")
	v = Verify(in, rep, Options{})
	assert.Equal(t, StatusMismatch, v.Status)
	assert.NotEmpty(t, v.Mismatches)
}

func TestVerifyReservationNotVerifiable(t *testing.T) {
	d := decimal.RequireFromString

	in := Input{
		Embedded: EmbeddedTotals{
			TotalReservationCost: &Money{BeforeTaxes: d("2.00")},
		},
	}
	rep := Report{}

	v := Verify(in, rep, Options{})
	assert.Equal(t, StatusNotVerifiable, v.Status)
}

func TestVerifyPropagatesReportWarnings(t *testing.T) {
	rep := Report{Warnings: []Warning{{Code: WarnPeriodNoTariff, Kind: KindWarning, PeriodIndex: intPtr(2)}}}

	v := Verify(Input{}, rep, Options{})

	require.Len(t, v.Warnings, 1)
	assert.Equal(t, WarnPeriodNoTariff, v.Warnings[0].Code)
	require.NotNil(t, v.Warnings[0].PeriodIndex)
	assert.Equal(t, 2, *v.Warnings[0].PeriodIndex)
}

func TestVerifyAfterTaxDerivable(t *testing.T) {
	d := decimal.RequireFromString
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }
	emb := &Money{BeforeTaxes: d("3.00"), Taxes: []TaxAmount{{Percent: dp("20")}}}
	in := Input{Embedded: EmbeddedTotals{TotalCost: emb}}
	rep := Report{TotalCost: Money{BeforeTaxes: d("3.00"), Taxes: []TaxAmount{{Percent: dp("20")}}}}
	v := Verify(in, rep, Options{})
	assert.Equal(t, StatusOK, v.Status)
}

func TestVerifyTotalAfterTaxMatches(t *testing.T) {
	d := decimal.RequireFromString
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }
	in := totalAfterTaxInput(d, dp)
	rep, err := Calculate(in, Options{CurrencyPrecision: ptrInt(2)})
	require.NoError(t, err)

	after, ok := rep.TotalCost.afterTax()
	require.True(t, ok)
	assert.True(t, after.Equal(d("3.60")), "got %s", after)

	in.Embedded.TotalCost = &Money{BeforeTaxes: d("3.00"), Taxes: []TaxAmount{{Percent: dp("20")}}}
	v := Verify(in, rep, Options{})

	assert.Equal(t, StatusOK, v.Status)
	assert.Len(t, v.Mismatches, 0)
}

func TestVerifyTotalAfterTaxMismatch(t *testing.T) {
	d := decimal.RequireFromString
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }
	in := totalAfterTaxInput(d, dp)
	rep, err := Calculate(in, Options{CurrencyPrecision: ptrInt(2)})
	require.NoError(t, err)

	in.Embedded.TotalCost = &Money{BeforeTaxes: d("3.00"), AfterTaxes: dp("3.99")}
	v := Verify(in, rep, Options{})

	assert.Equal(t, StatusMismatch, v.Status)
	foundAfterTaxMismatch := false
	for _, mismatch := range v.Mismatches {
		if mismatch.Field == "total_cost.after_taxes" {
			foundAfterTaxMismatch = true
		}
	}
	assert.True(t, foundAfterTaxMismatch, "expected total_cost.after_taxes mismatch")
}

func TestVerifyAfterTaxComputedNotDerivable_OK(t *testing.T) {
	d := decimal.RequireFromString

	embedded := EmbeddedTotals{TotalCost: &Money{BeforeTaxes: d("3.00")}}
	rep := Report{TotalCost: Money{BeforeTaxes: d("3.00")}}

	v := Verify(Input{Embedded: embedded}, rep, Options{})
	assert.Equal(t, StatusOK, v.Status)
}

func TestVerifyAfterTaxEmbeddedNotDerivable_NotVerifiable(t *testing.T) {
	d := decimal.RequireFromString
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }

	embedded := EmbeddedTotals{TotalCost: &Money{BeforeTaxes: d("3.00")}}
	rep := Report{TotalCost: Money{BeforeTaxes: d("3.00"), Taxes: []TaxAmount{{Percent: dp("20")}}}}

	v := Verify(Input{Embedded: embedded}, rep, Options{})
	assert.Equal(t, StatusNotVerifiable, v.Status)
	assert.Len(t, v.Mismatches, 0)
	require.Len(t, v.Warnings, 1)
	assert.Equal(t, WarnAfterTaxNotDerivable, v.Warnings[0].Code)
	assert.NotEqual(t, WarnUnsupportedRestriction, v.Warnings[0].Code)
}

func TestVerifyVolumeAuditMismatch(t *testing.T) {
	d := decimal.RequireFromString
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }

	in := Input{
		Periods: []Period{{Energy: dp("10")}},
		Embedded: EmbeddedTotals{
			TotalEnergy: dp("12"),
		},
	}
	rep := Report{}

	v := Verify(in, rep, Options{})
	assert.Equal(t, StatusMismatch, v.Status)

	foundTotalEnergy := false
	for _, mismatch := range v.Mismatches {
		if mismatch.Field != "total_energy" {
			continue
		}

		foundTotalEnergy = true
		assert.True(t, d("-2").Equal(mismatch.Delta), "delta = %s", mismatch.Delta)
	}
	assert.True(t, foundTotalEnergy, "expected total_energy mismatch")
}

func totalAfterTaxInput(d func(string) decimal.Decimal, dp func(string) *decimal.Decimal) Input {
	start := time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC)
	return Input{
		Version:  V221,
		Currency: "EUR",
		Start:    start,
		End:      start.Add(time.Hour),
		Tariffs: []Tariff{{
			Currency: "EUR",
			Elements: []Element{{
				Components: []PriceComponent{
					{Type: Energy, Price: d("0.30"), Taxes: []TaxAmount{{Percent: dp("20")}}, StepSize: 1},
				},
			}},
		}},
		Periods: []Period{{Start: start, Energy: dp("10"), TariffIndex: intPtr(0)}},
	}
}

func TestVerifyTotalTimeIncludesParking(t *testing.T) {
	d := decimal.RequireFromString
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }

	in := Input{
		Periods: []Period{{Time: dp("1")}, {ParkingTime: dp("0.5")}},
		Embedded: EmbeddedTotals{
			TotalTime:        dp("1.5"),
			TotalParkingTime: dp("0.5"),
		},
	}
	v := Verify(in, Report{}, Options{})
	assert.Equal(t, StatusOK, v.Status, "mismatches = %v", v.Mismatches)

	in.Embedded.TotalTime = dp("1")
	v = Verify(in, Report{}, Options{})
	assert.Equal(t, StatusMismatch, v.Status)

	in.Embedded.TotalTime = dp("1.5")
	in.Embedded.TotalParkingTime = dp("0.25")
	v = Verify(in, Report{}, Options{})
	require.Len(t, v.Mismatches, 1)
	assert.Equal(t, "total_parking_time", v.Mismatches[0].Field)
}

func TestVerifyToleranceIsPerUnit(t *testing.T) {
	d := decimal.RequireFromString
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }

	in := Input{
		Periods: []Period{{Energy: dp("10"), Time: dp("1")}},
		Embedded: EmbeddedTotals{
			TotalCost:   &Money{BeforeTaxes: d("3.01")},
			TotalEnergy: dp("10.2"),
			TotalTime:   dp("1.02"),
		},
	}
	rep := Report{TotalCost: Money{BeforeTaxes: d("3.00")}}

	fields := func(v Verdict) []string {
		out := []string{}
		for _, m := range v.Mismatches {
			out = append(out, m.Field)
		}
		return out
	}

	assert.ElementsMatch(t, []string{"total_cost", "total_energy", "total_time"}, fields(Verify(in, rep, Options{})))

	// The plain Tolerance keeps applying to every unit.
	assert.Empty(t, fields(Verify(in, rep, Options{Tolerance: d("0.2")})))

	// A per-unit tolerance only touches its own unit.
	assert.ElementsMatch(t, []string{"total_energy", "total_time"},
		fields(Verify(in, rep, Options{MoneyTolerance: dp("0.01")})))
	assert.ElementsMatch(t, []string{"total_cost", "total_time"},
		fields(Verify(in, rep, Options{EnergyTolerance: dp("0.2")})))
	assert.ElementsMatch(t, []string{"total_cost", "total_energy"},
		fields(Verify(in, rep, Options{TimeTolerance: dp("0.02")})))

	// A per-unit value overrides the default, including an explicit zero.
	assert.ElementsMatch(t, []string{"total_cost"},
		fields(Verify(in, rep, Options{Tolerance: d("0.2"), MoneyTolerance: dp("0")})))
}
