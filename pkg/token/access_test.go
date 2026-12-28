package token

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccessTokenRoundTrip(t *testing.T) {
	for _, kind := range []string{AccessKindUser, AccessKindService} {
		value, err := NewAccess(kind)
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(value, "klt_"+kind+"_"))
		require.True(t, IsAccess(value))

		parsed, err := ParseAccess(value)
		require.NoError(t, err)
		require.Equal(t, kind, parsed)

		require.Len(t, HashAccess(value), 64)
		require.NotContains(t, AccessHint(value), value[12:])
	}

	_, err := NewAccess("scim")
	require.ErrorIs(t, err, ErrAccessMalformed)
}

func TestParseAccessRefuses(t *testing.T) {
	value, err := NewAccess(AccessKindUser)
	require.NoError(t, err)

	flipped := value[:len(value)-1] + "!"
	other := strings.Replace(value, "_pat_", "_scim_", 1)

	for name, input := range map[string]string{
		"empty":        "",
		"session":      "eyJhbGciOi.payload.sig",
		"no parts":     "klt_pat",
		"short":        "klt_pat_abc",
		"bad checksum": flipped,
		"unknown kind": other,
		"changed body": "klt_pat_" + strings.Repeat("A", 32) + value[len(value)-6:],
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseAccess(input)
			require.ErrorIs(t, err, ErrAccessMalformed)
		})
	}
}

func TestAccessTokensAreUnique(t *testing.T) {
	first, err := NewAccess(AccessKindUser)
	require.NoError(t, err)

	second, err := NewAccess(AccessKindUser)
	require.NoError(t, err)

	require.NotEqual(t, first, second)
	require.NotEqual(t, HashAccess(first), HashAccess(second))
}
