package types_test

import (
	"encoding/json"
	"testing"

	"github.com/shiv3/gocpi/core/types"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type payload struct {
	Required types.Number  `json:"required"`
	Optional *types.Number `json:"optional,omitempty"`
}

func TestNumberMarshalsAsUnquotedJSONNumber(t *testing.T) {
	cases := map[string]string{
		"integer":     "10",
		"fraction":    "1.5",
		"negative":    "-0.25",
		"zero":        "0",
		"large":       "123456789012345678901234567890.123456789",
		"very small":  "0.000000000000000000000001",
		"trailing 0s": "3.1400",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(types.RequireNumber(in))
			require.NoError(t, err)
			assert.Equal(t, types.RequireNumber(in).String(), string(b))
			assert.NotContains(t, string(b), `"`)
			assert.True(t, json.Valid(b))
		})
	}
}

func TestNumberZeroValueMarshalsAsZero(t *testing.T) {
	b, err := json.Marshal(types.Number{})
	require.NoError(t, err)
	assert.Equal(t, "0", string(b))
}

func TestNumberMarshalIgnoresGlobalDecimalSetting(t *testing.T) {
	for _, flag := range []bool{false, true} {
		old := decimal.MarshalJSONWithoutQuotes
		decimal.MarshalJSONWithoutQuotes = flag
		b, err := json.Marshal(types.RequireNumber("1.5"))
		decimal.MarshalJSONWithoutQuotes = old
		require.NoError(t, err)
		assert.Equal(t, "1.5", string(b), "MarshalJSONWithoutQuotes=%v", flag)
	}
}

func TestNumberInStructPointerAndOmitempty(t *testing.T) {
	b, err := json.Marshal(payload{Required: types.RequireNumber("2.5")})
	require.NoError(t, err)
	assert.JSONEq(t, `{"required":2.5}`, string(b))
	assert.NotContains(t, string(b), `"2.5"`)

	opt := types.RequireNumber("0.30")
	b, err = json.Marshal(payload{Required: types.RequireNumber("1"), Optional: &opt})
	require.NoError(t, err)
	assert.Equal(t, `{"required":1,"optional":0.3}`, string(b))
}

func TestNumberUnmarshal(t *testing.T) {
	var p payload
	require.NoError(t, json.Unmarshal([]byte(`{"required":12.5,"optional":"7.25"}`), &p))
	assert.Equal(t, "12.5", p.Required.String())
	require.NotNil(t, p.Optional)
	assert.Equal(t, "7.25", p.Optional.String())

	require.NoError(t, json.Unmarshal([]byte(`{"required":"3"}`), &p))
	assert.Equal(t, "3", p.Required.String())
}

func TestNumberUnmarshalNullIntoPointer(t *testing.T) {
	opt := types.RequireNumber("1")
	p := payload{Optional: &opt}
	require.NoError(t, json.Unmarshal([]byte(`{"required":1,"optional":null}`), &p))
	assert.Nil(t, p.Optional)
}

func TestNumberUnmarshalRejectsGarbage(t *testing.T) {
	var n types.Number
	assert.Error(t, json.Unmarshal([]byte(`"abc"`), &n))
	assert.Error(t, json.Unmarshal([]byte(`true`), &n))
}

func TestNumberRoundTripPreservesPrecision(t *testing.T) {
	for _, in := range []string{"0.1", "123456789012345678901234567890.123456789", "-0.000000000000000000000001", "100.00"} {
		want := types.RequireNumber(in)
		b, err := json.Marshal(want)
		require.NoError(t, err)
		var got types.Number
		require.NoError(t, json.Unmarshal(b, &got))
		assert.True(t, want.Equal(got.Decimal), "%s -> %s", in, got)
		assert.Equal(t, want.String(), got.String())
	}
}

func TestNewNumberAndRequireNumber(t *testing.T) {
	d := decimal.RequireFromString("4.2")
	assert.True(t, types.NewNumber(d).Equal(d))
	assert.True(t, types.RequireNumber("4.2").Equal(d))
	assert.Panics(t, func() { types.RequireNumber("nope") })
}
