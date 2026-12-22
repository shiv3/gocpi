package core_test

import (
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/stretchr/testify/require"
)

func TestResolveSameOrigin(t *testing.T) {
	const base = "https://cpo.example/ocpi/2.2.1/locations"
	ok := []struct{ next, want string }{
		{"https://cpo.example/ocpi/2.2.1/locations?offset=50", "https://cpo.example/ocpi/2.2.1/locations?offset=50"},
		{"https://CPO.example:443/ocpi/2.2.1/locations?offset=50", "https://CPO.example:443/ocpi/2.2.1/locations?offset=50"},
		{"/ocpi/2.2.1/locations?offset=50", "https://cpo.example/ocpi/2.2.1/locations?offset=50"},
		{"locations?offset=50", "https://cpo.example/ocpi/2.2.1/locations?offset=50"},
		{"//cpo.example/x", "https://cpo.example/x"},
		{"?offset=50", "https://cpo.example/ocpi/2.2.1/locations?offset=50"},
	}
	for _, tc := range ok {
		got, err := core.ResolveSameOrigin(base, tc.next)
		require.NoError(t, err, tc.next)
		require.Equal(t, tc.want, got, tc.next)
		require.NoError(t, core.CheckSameOrigin(base, tc.next), tc.next)
	}

	bad := []string{
		"",
		"https://attacker.example/x",
		"https://cpo.example.attacker.example/x",
		"https://cpo.example:8443/x", // other port
		"http://cpo.example/x",       // scheme downgrade
		"https://user@cpo.example/x", // credentials
		"https://cpo.example@evil.example/x",
		"//evil.example/x",
		"ftp://cpo.example/x",
		"javascript:alert(1)",
		"https://cpo.example:80/x",
		"%zz",
	}
	for _, next := range bad {
		_, err := core.ResolveSameOrigin(base, next)
		require.Error(t, err, next)
		require.Error(t, core.CheckSameOrigin(base, next), next)
	}

	// Default ports are equal to explicit ones; an explicit port in base counts.
	require.NoError(t, core.CheckSameOrigin("http://h.example:80/a", "http://h.example/b"))
	require.NoError(t, core.CheckSameOrigin("http://127.0.0.1:9000/a", "http://127.0.0.1:9000/b"))
	require.Error(t, core.CheckSameOrigin("http://127.0.0.1:9000/a", "http://127.0.0.1:9001/b"))
	require.NoError(t, core.CheckSameOrigin("http://[::1]:9000/a", "/b"))
	require.Error(t, core.CheckSameOrigin("http://[::1]:9000/a", "http://[::1]:9001/b"))
}
