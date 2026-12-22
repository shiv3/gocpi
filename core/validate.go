package core

import (
	"reflect"

	"github.com/go-playground/validator/v10"
)

var defaultValidator = validator.New(validator.WithRequiredStructEnabled())

// Validate checks v against the `validate` struct tags that gocpi generates on
// OCPI types (required, len, max, min, ...). v must be a struct or a pointer to
// a struct; it returns a non-nil error describing any constraint failures.
//
// This is the struct-tag layer of validation. Callers typically validate
// inbound request bodies in their handlers and outbound objects before sending.
func Validate(v any) error {
	return defaultValidator.Struct(v)
}

// RegisterNullable teaches [Validate] to look inside the given
// [types.Nullable] instantiations, so `validate` tags on a Nullable field are
// enforced on the held value (an unset or null field is skipped). Pass a zero
// value of each instantiation, e.g. types.Nullable[string]{}.
//
// The generated version packages register every instantiation they use, so
// this is only needed for your own structs. It is not safe to call
// concurrently with [Validate]; call it from init.
func RegisterNullable(instances ...interface{ ValidationValue() any }) {
	args := make([]any, len(instances))
	for i, in := range instances {
		args[i] = in
	}
	defaultValidator.RegisterCustomTypeFunc(func(v reflect.Value) any {
		return v.Interface().(interface{ ValidationValue() any }).ValidationValue()
	}, args...)
}
