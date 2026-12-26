package v221_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pricing "github.com/shiv3/gocpi/core/pricing"
	"github.com/shiv3/gocpi/core/types"
	"github.com/shiv3/gocpi/v221"
)

func vatCDR() (v221.CDR, v221.Tariff) {
	d := types.RequireNumber
	start := types.NewDateTime(time.Date(2026, 6, 24, 9, 0, 0, 0, time.UTC))
	vat := d("21")
	tariff := v221.Tariff{
		ID: "vat", Currency: "EUR",
		Elements: []v221.TariffElement{{PriceComponents: []v221.PriceComponent{
			{Type: "ENERGY", Price: d("0.30"), VAT: &vat, StepSize: 1},
			{Type: "FLAT", Price: d("1.00"), VAT: &vat, StepSize: 1},
		}}},
		LastUpdated: start,
	}
	id := "vat"
	cdr := v221.CDR{
		CountryCode: "NL", Currency: "EUR",
		StartDateTime:   start,
		EndDateTime:     types.NewDateTime(start.Add(time.Hour)),
		Tariffs:         []v221.Tariff{tariff},
		ChargingPeriods: []v221.ChargingPeriod{energyPeriod(start, &id, d("10"))},
		TotalEnergy:     d("10"), TotalTime: d("0"),
		LastUpdated: start,
	}
	return cdr, tariff
}

// ECO-08: every sub-total of the report carries the after-tax amount, so a
// report can be copied into a CDR and verified for a VAT tariff.
func TestReportSubTotalsCarryAfterTaxes(t *testing.T) {
	cdr, tariff := vatCDR()
	opts := pricing.Options{CurrencyPrecision: ptrInt(2)}
	rep, err := v221.CalculateWithTariff(cdr, tariff, opts)
	require.NoError(t, err)

	for name, m := range map[string]pricing.Money{
		"total":  rep.TotalCost,
		"energy": rep.TotalEnergyCost,
		"fixed":  rep.TotalFixedCost,
	} {
		require.NotNil(t, m.AfterTaxes, name)
	}
	assert.Equal(t, "3.63", rep.TotalEnergyCost.AfterTaxes.String())
	assert.Equal(t, "1.21", rep.TotalFixedCost.AfterTaxes.String())
	assert.Equal(t, "4.84", rep.TotalCost.AfterTaxes.String())
}

func TestApplyReportMakesVATCDRVerifiable(t *testing.T) {
	cdr, tariff := vatCDR()
	opts := pricing.Options{CurrencyPrecision: ptrInt(2)}
	rep, err := v221.CalculateWithTariff(cdr, tariff, opts)
	require.NoError(t, err)

	v221.ApplyPricingReport(&cdr, rep)
	require.NotNil(t, cdr.TotalEnergyCost)
	require.NotNil(t, cdr.TotalEnergyCost.InclVAT)
	require.NotNil(t, cdr.TotalFixedCost)
	assert.Nil(t, cdr.TotalTimeCost, "zero sub-totals are left unset")
	assert.Equal(t, "4.84", cdr.TotalCost.InclVAT.String())

	verdict, err := v221.VerifyCDR(cdr, opts)
	require.NoError(t, err)
	assert.Equal(t, pricing.StatusOK, verdict.Status, "verdict: %#v", verdict)
}
