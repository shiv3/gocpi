// Package types defines OCPI primitive types shared across protocol versions.
package types

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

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

// DateTime is an OCPI DateTime: an RFC 3339 timestamp that is always UTC.
//
// OCPI states that all timestamps are UTC and that a missing timezone
// designator implies UTC, so DateTime accepts both "2015-06-29T20:39:09Z" and
// the zone-less "2015-06-29T20:39:09" (with or without fractional seconds).
// A value carrying an explicit offset, such as "+09:00", is converted to UTC.
//
// It embeds [time.Time], so all time.Time methods are available. When
// marshalling, DateTime always writes UTC with a trailing "Z" and at most
// millisecond precision (trailing zeros trimmed, finer precision truncated),
// e.g. "2015-06-29T20:39:09.5Z". This keeps the value within the 25-character
// limit the OCPI specification places on DateTime (string(25)).
//
// The zero value marshals as "0001-01-01T00:00:00Z", like time.Time. As with
// time.Time, unmarshalling JSON null leaves the value unchanged; use a pointer
// for optional fields.
type DateTime struct {
	time.Time
}

// dateTimeLayout is the marshal layout: UTC, milliseconds at most, no trailing zeros.
const dateTimeLayout = "2006-01-02T15:04:05.999Z"

// NewDateTime wraps t as a DateTime in UTC.
func NewDateTime(t time.Time) DateTime {
	return DateTime{Time: t.UTC()}
}

// ParseDateTime parses an OCPI DateTime string. See [DateTime] for the accepted forms.
func ParseDateTime(s string) (DateTime, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		var zerr error
		// time.Parse accepts fractional seconds even when the layout has none.
		t, zerr = time.Parse("2006-01-02T15:04:05", s)
		if zerr != nil {
			return DateTime{}, fmt.Errorf("types: invalid DateTime %q: %w", s, err)
		}
	}
	return NewDateTime(t), nil
}

// RequireDateTime parses s and panics on failure. It is intended for constants and tests.
func RequireDateTime(s string) DateTime {
	d, err := ParseDateTime(s)
	if err != nil {
		panic(err)
	}
	return d
}

// String formats d as it is marshalled to JSON, without the quotes.
func (d DateTime) String() string {
	return d.UTC().Format(dateTimeLayout)
}

// MarshalText implements [encoding.TextMarshaler].
func (d DateTime) MarshalText() ([]byte, error) {
	return []byte(d.String()), nil
}

// UnmarshalText implements [encoding.TextUnmarshaler].
func (d *DateTime) UnmarshalText(b []byte) error {
	v, err := ParseDateTime(string(b))
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// MarshalJSON encodes d as a quoted UTC string.
func (d DateTime) MarshalJSON() ([]byte, error) {
	return []byte(`"` + d.String() + `"`), nil
}

// UnmarshalJSON decodes a JSON string; JSON null is a no-op.
func (d *DateTime) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("types: DateTime must be a JSON string: %w", err)
	}
	return d.UnmarshalText([]byte(s))
}
