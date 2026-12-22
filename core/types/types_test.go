package types_test

import (
	"encoding/json"
	"testing"
	"time"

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

func TestDateTimeUnmarshal(t *testing.T) {
	want := time.Date(2015, 6, 29, 20, 39, 9, 0, time.UTC)
	cases := map[string]time.Time{
		`"2015-06-29T20:39:09Z"`:          want,
		`"2015-06-29T20:39:09"`:           want, // no zone: UTC
		`"2015-06-29T20:39:09.5"`:         want.Add(500 * time.Millisecond),
		`"2015-06-29T20:39:09.123456Z"`:   want.Add(123456 * time.Microsecond),
		`"2015-06-29T22:39:09+02:00"`:     want,
		`"2015-06-29T15:39:09-05:00"`:     want,
		`"2015-06-29T20:39:09.250+00:00"`: want.Add(250 * time.Millisecond),
	}
	for in, exp := range cases {
		var d types.DateTime
		require.NoError(t, json.Unmarshal([]byte(in), &d), in)
		assert.True(t, d.Equal(exp), "%s => %s", in, d)
		assert.Equal(t, time.UTC, d.Location(), in)
	}
}

func TestDateTimeUnmarshalErrors(t *testing.T) {
	for _, in := range []string{`"not a date"`, `"2015-06-29"`, `"2015-06-29 20:39:09"`, `12`, `{}`} {
		var d types.DateTime
		assert.Error(t, json.Unmarshal([]byte(in), &d), in)
	}
}

func TestDateTimeMarshal(t *testing.T) {
	cases := map[string]types.DateTime{
		`"2015-06-29T20:39:09Z"`:     types.NewDateTime(time.Date(2015, 6, 29, 20, 39, 9, 0, time.UTC)),
		`"2015-06-29T20:39:09.5Z"`:   types.NewDateTime(time.Date(2015, 6, 29, 20, 39, 9, 500_000_000, time.UTC)),
		`"2015-06-29T20:39:09.123Z"`: types.NewDateTime(time.Date(2015, 6, 29, 20, 39, 9, 123_456_789, time.UTC)), // truncated to ms
		// offset converted to UTC
		`"2015-06-29T11:39:09Z"`: types.NewDateTime(time.Date(2015, 6, 29, 20, 39, 9, 0, time.FixedZone("JST", 9*3600))),
		`"0001-01-01T00:00:00Z"`: {},
	}
	for want, d := range cases {
		b, err := json.Marshal(d)
		require.NoError(t, err)
		assert.Equal(t, want, string(b))
		assert.LessOrEqual(t, len(b)-2, 25, "spec limits DateTime to 25 characters")
	}
}

func TestDateTimeAsLiteralStruct(t *testing.T) {
	// A DateTime built from a +09:00 value marshals as UTC even without NewDateTime.
	d := types.DateTime{Time: time.Date(2026, 1, 1, 9, 0, 0, 0, time.FixedZone("JST", 9*3600))}
	b, err := json.Marshal(d)
	require.NoError(t, err)
	assert.Equal(t, `"2026-01-01T00:00:00Z"`, string(b))
}

type dtPayload struct {
	Required types.DateTime  `json:"required"`
	Optional *types.DateTime `json:"optional,omitempty"`
}

func TestDateTimeInStruct(t *testing.T) {
	var p dtPayload
	require.NoError(t, json.Unmarshal([]byte(`{"required":"2026-12-01T10:00:00","optional":null}`), &p))
	assert.Equal(t, "2026-12-01T10:00:00Z", p.Required.String())
	assert.Nil(t, p.Optional)

	b, err := json.Marshal(p)
	require.NoError(t, err)
	assert.JSONEq(t, `{"required":"2026-12-01T10:00:00Z"}`, string(b))
}

func TestRequireDateTime(t *testing.T) {
	assert.Equal(t, "2026-01-02T03:04:05Z", types.RequireDateTime("2026-01-02T03:04:05").String())
	assert.Panics(t, func() { types.RequireDateTime("x") })
}
