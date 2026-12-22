package core

import (
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/shiv3/gocpi/core/status"
)

// invalidParam builds the 2001 "invalid or missing parameters" error answered
// with HTTP 400 for a bad or absent query parameter.
func invalidParam(format string, args ...any) *status.Error {
	return &status.Error{
		Code:       status.InvalidParameters,
		Message:    fmt.Sprintf(format, args...),
		HTTPStatus: http.StatusBadRequest,
	}
}

// RequiredQuery parses the required query parameter name with parse. A missing
// or empty parameter, or one parse rejects, yields a 2001 (invalid or missing
// parameters) error with HTTP status 400. Generated handlers use it.
func RequiredQuery[T any](q url.Values, name string, parse func(string) (T, error)) (T, *status.Error) {
	var zero T
	raw := q.Get(name)
	if raw == "" {
		return zero, invalidParam("missing required query parameter %q", name)
	}
	v, err := parse(raw)
	if err != nil {
		return zero, invalidParam("invalid query parameter %q: %v", name, err)
	}
	return v, nil
}

// OptionalQuery is like RequiredQuery for an optional parameter: it returns nil
// when the parameter is absent or empty, and a 2001 error when it is present
// but parse rejects it.
func OptionalQuery[T any](q url.Values, name string, parse func(string) (T, error)) (*T, *status.Error) {
	raw := q.Get(name)
	if raw == "" {
		return nil, nil
	}
	v, err := parse(raw)
	if err != nil {
		return nil, invalidParam("invalid query parameter %q: %v", name, err)
	}
	return &v, nil
}

// ParseString is the identity parser for string query parameters.
func ParseString(s string) (string, error) { return s, nil }

// ParseTime parses an RFC 3339 timestamp query parameter.
func ParseTime(s string) (time.Time, error) { return time.Parse(time.RFC3339, s) }

// FormatTime renders t as an RFC 3339 UTC query parameter value.
func FormatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }
