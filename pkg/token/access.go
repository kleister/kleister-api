package token

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"strings"

	"github.com/kleister/kleister-api/pkg/secret"
)

const (
	// AccessPrefix starts every access token, so a secret scanner and the
	// authentication tell it from a session token at a glance.
	AccessPrefix = "klt"

	// AccessKindUser is the kind of the personal access tokens of a user, pat.
	AccessKindUser = "pat"

	// AccessKindService is the kind of the tokens of a service account, sat.
	AccessKindService = "sat"

	accessRandom   = 32
	accessChecksum = 6
	base62         = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	// ErrAccessMalformed is returned for a string that is no access token.
	ErrAccessMalformed = errors.New("malformed access token")
)

// NewAccess generates the secret of an access token of the kind. It looks like
// klt_<kind>_<random><checksum>: the checksum covers everything before it, so
// scanners find leaked tokens without false positives and a mistyped token is
// refused before it costs a lookup. The secret is shown once, only its hash is
// stored.
func NewAccess(kind string) (string, error) {
	if kind != AccessKindUser && kind != AccessKindService {
		return "", ErrAccessMalformed
	}

	random := secret.Generate(accessRandom)

	if len(random) != accessRandom {
		return "", errors.New("failed to generate an access token")
	}

	body := AccessPrefix + "_" + kind + "_" + random

	return body + checksum(body), nil
}

// IsAccess tells whether the credential has the shape of an access token, no
// matter whether it is valid.
func IsAccess(value string) bool {
	return strings.HasPrefix(value, AccessPrefix+"_")
}

// ParseAccess checks the shape and the checksum of an access token and returns
// its kind.
func ParseAccess(value string) (string, error) {
	parts := strings.SplitN(value, "_", 3)

	if len(parts) != 3 || parts[0] != AccessPrefix {
		return "", ErrAccessMalformed
	}

	if parts[1] != AccessKindUser && parts[1] != AccessKindService {
		return "", ErrAccessMalformed
	}

	if len(parts[2]) != accessRandom+accessChecksum {
		return "", ErrAccessMalformed
	}

	body := value[:len(value)-accessChecksum]

	if subtle.ConstantTimeCompare([]byte(checksum(body)), []byte(value[len(value)-accessChecksum:])) != 1 {
		return "", ErrAccessMalformed
	}

	return parts[1], nil
}

// HashAccess returns the hash an access token is stored and looked up by.
func HashAccess(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}

// AccessHint is what may be shown of a token later on to tell tokens apart:
// the start of the secret, never enough to use it.
func AccessHint(value string) string {
	parts := strings.SplitN(value, "_", 3)

	if len(parts) != 3 || len(parts[2]) < 4 {
		return ""
	}

	return parts[0] + "_" + parts[1] + "_" + parts[2][:4] + "..."
}

func checksum(body string) string {
	sum := crc32.ChecksumIEEE([]byte(body))
	out := make([]byte, accessChecksum)

	for i := accessChecksum - 1; i >= 0; i-- {
		out[i] = base62[sum%62]
		sum /= 62
	}

	return string(out)
}
