package token

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccessTokenRoundTrip(t *testing.T) {
	secret, prefix, hash, err := NewAccess(AccessPersonal)
	require.NoError(t, err)

	require.True(t, IsAccess(secret))
	require.NoError(t, ValidAccess(secret))
	require.True(t, strings.HasPrefix(secret, prefix))
	require.Len(t, prefix, 14)
	require.True(t, strings.HasPrefix(secret, "klt_pat_"))
	require.Equal(t, HashAccess(secret), hash)
	require.Len(t, hash, 64)
	require.NotContains(t, hash, secret)
}

func TestAccessTokensAreUnique(t *testing.T) {
	a, _, _, err := NewAccess(AccessPersonal)
	require.NoError(t, err)

	b, _, _, err := NewAccess(AccessPersonal)
	require.NoError(t, err)

	require.NotEqual(t, a, b)
}

func TestServiceAccountTokenKind(t *testing.T) {
	secret, _, _, err := NewAccess(AccessService)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(secret, "klt_sat_"))
	require.NoError(t, ValidAccess(secret))

	_, _, _, err = NewAccess("admin")
	require.Error(t, err)

	other := strings.Replace(secret, "klt_sat_", "klt_xyz_", 1)
	require.ErrorIs(t, ValidAccess(other), ErrInvalidAccess)
}

func TestInvalidAccessTokens(t *testing.T) {
	secret, _, _, err := NewAccess(AccessPersonal)
	require.NoError(t, err)

	flipped := secret[:len(secret)-1] + "0"

	if flipped == secret {
		flipped = secret[:len(secret)-1] + "1"
	}

	for name, text := range map[string]string{
		"empty":     "",
		"no prefix": strings.Replace(secret, "klt_", "abc_", 1),
		"short":     secret[:20],
		"long":      secret + "a",
		"checksum":  flipped,
		"body":      secret[:5] + "X" + secret[6:],
	} {
		t.Run(name, func(t *testing.T) {
			if name == "body" && secret[5] == 'X' {
				t.Skip("unchanged")
			}

			require.ErrorIs(t, ValidAccess(text), ErrInvalidAccess)
		})
	}
}

func TestSameHash(t *testing.T) {
	require.True(t, SameHash("a", "a"))
	require.False(t, SameHash("a", "b"))
}
