package types

import (
	"bytes"
	"encoding/json"
)

type nullableState uint8

const (
	stateUnset nullableState = iota // zero value: the field was not sent
	stateNull                       // explicit JSON null
	stateValue                      // a value
)

// Nullable is a three-state optional value for the optional fields of OCPI
// PATCH objects: not sent (unset), explicitly null, or a value.
//
// A pointer or slice with `omitempty` cannot tell "leave this field alone" from
// "clear this field": both decode to nil, and a nil field can never be sent as
// null. Nullable keeps the three cases apart:
//
//	{}               -> unset (the zero value)
//	{"name": null}   -> null
//	{"name": "x"}    -> value "x"
//
// Use it with the `omitzero` JSON option so the unset state is left out when
// marshalling; a null is written as null and a value as the value:
//
//	Name types.Nullable[string] `json:"name,omitzero"`
//
// The zero value is unset. Construct values with [Some] and [Null].
type Nullable[T any] struct {
	value T
	state nullableState
}

// Some returns a Nullable holding v.
func Some[T any](v T) Nullable[T] { return Nullable[T]{value: v, state: stateValue} }

// Null returns a Nullable that is explicitly null (the field is sent as null).
func Null[T any]() Nullable[T] { return Nullable[T]{state: stateNull} }

// Get returns the value and true if n holds a value, or the zero value and
// false if n is unset or null.
func (n Nullable[T]) Get() (T, bool) {
	if n.state != stateValue {
		var zero T
		return zero, false
	}
	return n.value, true
}

// IsSet reports whether the field was sent at all, either as null or as a value.
func (n Nullable[T]) IsSet() bool { return n.state != stateUnset }

// IsNull reports whether the field was sent as an explicit null.
func (n Nullable[T]) IsNull() bool { return n.state == stateNull }

// IsZero reports whether n is unset. It is what `json:",omitzero"` consults, so
// an unset field is omitted when marshalling.
func (n Nullable[T]) IsZero() bool { return n.state == stateUnset }

// ValidationValue returns the held value, or nil if n is unset or null. It lets
// the validator in package core check `validate` tags against the inner value;
// see core.RegisterNullable.
func (n Nullable[T]) ValidationValue() any {
	if n.state != stateValue {
		return nil
	}
	return n.value
}

// MarshalJSON writes the value, or null if n is null or unset. Unset fields
// are normally omitted by `omitzero` before this is reached.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if n.state != stateValue {
		return []byte("null"), nil
	}
	return json.Marshal(n.value)
}

// UnmarshalJSON decodes null as the null state and anything else as a value.
// encoding/json calls it with null for non-pointer Unmarshalers, which is what
// makes the null state observable.
func (n *Nullable[T]) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		*n = Nullable[T]{state: stateNull}
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*n = Nullable[T]{value: v, state: stateValue}
	return nil
}
