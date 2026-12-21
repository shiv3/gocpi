// Package types defines OCPI primitive types shared across protocol versions.
package types

import "github.com/shopspring/decimal"

// CiString is an OCPI case-insensitive string. Its maximum length is enforced
// via validate tags on the fields that use it (e.g. `validate:"max=36"`).
type CiString = string

// Number is an OCPI decimal number.
//
// It embeds [decimal.Decimal], so arithmetic, comparison and formatting work as
// usual, and precision is preserved. Unlike a bare decimal.Decimal, which
// marshals to a quoted JSON string, Number always marshals to an unquoted JSON
// number as required by OCPI, regardless of the process-wide
// decimal.MarshalJSONWithoutQuotes setting. Unmarshalling accepts both JSON
// numbers and quoted numbers.
type Number struct {
	decimal.Decimal
}

// NewNumber wraps d as a Number.
func NewNumber(d decimal.Decimal) Number {
	return Number{Decimal: d}
}

// RequireNumber parses s as a Number and panics if s is not a valid decimal.
// It is intended for constants and tests, like [decimal.RequireFromString].
func RequireNumber(s string) Number {
	return Number{Decimal: decimal.RequireFromString(s)}
}

// MarshalJSON encodes n as an unquoted JSON number.
func (n Number) MarshalJSON() ([]byte, error) {
	return []byte(n.String()), nil
}
