package types_test

import (
	"encoding/json"
	"testing"

	"github.com/shiv3/gocpi/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type patch struct {
	Name  types.Nullable[string]         `json:"name,omitzero"`
	Count types.Nullable[int]            `json:"count,omitzero"`
	List  types.Nullable[[]string]       `json:"list,omitzero"`
	When  types.Nullable[types.DateTime] `json:"when,omitzero"`
	Req   string                         `json:"req"`
}

func TestNullableDecodesThreeStates(t *testing.T) {
	var unset, null, val patch
	require.NoError(t, json.Unmarshal([]byte(`{"req":"r"}`), &unset))
	require.NoError(t, json.Unmarshal([]byte(`{"name":null,"req":"r"}`), &null))
	require.NoError(t, json.Unmarshal([]byte(`{"name":"x","req":"r"}`), &val))

	assert.False(t, unset.Name.IsSet())
	assert.False(t, unset.Name.IsNull())
	assert.True(t, unset.Name.IsZero())

	assert.True(t, null.Name.IsSet())
	assert.True(t, null.Name.IsNull())
	_, ok := null.Name.Get()
	assert.False(t, ok)

	assert.True(t, val.Name.IsSet())
	assert.False(t, val.Name.IsNull())
	v, ok := val.Name.Get()
	assert.True(t, ok)
	assert.Equal(t, "x", v)
}

func TestNullableEmptyValueIsNotNull(t *testing.T) {
	var p patch
	require.NoError(t, json.Unmarshal([]byte(`{"name":"","count":0,"list":[]}`), &p))
	for _, isNull := range []bool{p.Name.IsNull(), p.Count.IsNull(), p.List.IsNull()} {
		assert.False(t, isNull)
	}
	v, ok := p.Name.Get()
	assert.True(t, ok)
	assert.Equal(t, "", v)
	l, ok := p.List.Get()
	assert.True(t, ok)
	assert.Empty(t, l)
}

func TestNullableMarshal(t *testing.T) {
	b, err := json.Marshal(patch{Req: "r"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"req":"r"}`, string(b), "unset is omitted")

	b, err = json.Marshal(patch{
		Name: types.Null[string](), Count: types.Some(0), List: types.Some([]string{"a"}),
		When: types.Some(types.RequireDateTime("2026-01-02T03:04:05")), Req: "r",
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":null,"count":0,"list":["a"],"when":"2026-01-02T03:04:05Z","req":"r"}`, string(b))
}

func TestNullableRoundTrip(t *testing.T) {
	in := patch{Name: types.Null[string](), Count: types.Some(3), Req: "r"}
	b, err := json.Marshal(in)
	require.NoError(t, err)
	var out patch
	require.NoError(t, json.Unmarshal(b, &out))
	assert.Equal(t, in, out)
}

func TestNullableDecodeErrorAndReuse(t *testing.T) {
	var p patch
	assert.Error(t, json.Unmarshal([]byte(`{"count":"x"}`), &p))

	// Decoding into a reused struct overwrites the previous state.
	require.NoError(t, json.Unmarshal([]byte(`{"name":"x"}`), &p))
	require.NoError(t, json.Unmarshal([]byte(`{"name":null}`), &p))
	assert.True(t, p.Name.IsNull())
}
