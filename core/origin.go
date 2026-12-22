package core

import (
	"fmt"
	"net/url"
	"strings"
)

// ResolveSameOrigin resolves next, a pagination URL taken from a peer's
// Link: rel="next" header, against base (the URL the client is bound to) and
// returns the absolute URL to request. It fails unless the result has the same
// origin as base: the same scheme and the same host and port (default ports are
// treated as equal to the explicit ones). Only http and https are accepted,
// and a URL embedding credentials is rejected.
//
// Client.Do attaches the Authorization token to whatever URL it is given, so a
// peer that returns a next link to another host would otherwise receive the
// token. The generated Get<X>Next methods call this before sending anything.
func ResolveSameOrigin(base, next string) (string, error) {
	if next == "" {
		return "", fmt.Errorf("core: empty next URL")
	}
	bu, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("core: invalid base URL: %w", err)
	}
	nu, err := url.Parse(next)
	if err != nil {
		return "", fmt.Errorf("core: invalid next URL: %w", err)
	}
	// A relative reference is resolved against the base first.
	ru := bu.ResolveReference(nu)
	if nu.User != nil {
		return "", fmt.Errorf("core: next URL must not carry credentials")
	}
	if ru.Scheme != "http" && ru.Scheme != "https" {
		return "", fmt.Errorf("core: next URL scheme %q is not http or https", ru.Scheme)
	}
	if originOf(ru) != originOf(bu) {
		return "", fmt.Errorf("core: next URL %s is not on the same origin as %s", originOf(ru), originOf(bu))
	}
	return ru.String(), nil
}

// CheckSameOrigin is ResolveSameOrigin without the resolved URL: it returns an
// error when next (absolute or relative to base) is not on base's origin.
func CheckSameOrigin(base, next string) error {
	_, err := ResolveSameOrigin(base, next)
	return err
}

// originOf renders scheme://host:port with the scheme and host lower-cased and
// the default port made explicit, so equal origins compare equal as strings.
func originOf(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		switch scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") { // IPv6 literal
		host = "[" + host + "]"
	}
	return scheme + "://" + host + ":" + port
}
