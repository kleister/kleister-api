package token

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"
)

const (
	// AccessPrefix starts every access token, secret scanners look for it.
	AccessPrefix = "klt_"

	// accessBody is the number of random bytes of an access token.
	accessBody = 32

	// AccessPersonal is the kind of a personal access token (pat) of a user.
	AccessPersonal = "pat"

	// AccessService is the kind of a service account token (sat).
	AccessService = "sat"

	// accessLength is the length of a complete token: the prefix, the kind,
	// the base64 body and the checksum of eight hex characters.
	accessLength = len(AccessPrefix) + 4 + 43 + 8

	// accessShown is how many characters of a token are shown to identify it.
	accessShown = len(AccessPrefix) + 4 + 6
)

// ErrInvalidAccess is returned for a text that is no access token.
var ErrInvalidAccess = errors.New("invalid access token")

// IsAccess reports whether the text looks like an access token by its prefix.
func IsAccess(text string) bool {
	return strings.HasPrefix(text, AccessPrefix)
}

func checksum(body string) string {
	return fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(body)))
}

// NewAccess generates an access token of the form klt_<kind>_<random><checksum>
// with the kind pat or sat. The secret is shown once, the prefix identifies the
// token in lists and the hash is what gets stored.
func NewAccess(kind string) (secret, prefix, hash string, err error) {
	if kind != AccessPersonal && kind != AccessService {
		return "", "", "", fmt.Errorf("unknown access token kind %q", kind)
	}

	random := make([]byte, accessBody)

	if _, err := rand.Read(random); err != nil {
		return "", "", "", fmt.Errorf("failed to generate access token: %w", err)
	}

	body := AccessPrefix + kind + "_" + base64.RawURLEncoding.EncodeToString(random)
	secret = body + checksum(body)

	return secret, secret[:accessShown], HashAccess(secret), nil
}

// ValidAccess checks the format and the checksum of a token without touching
// any storage, so garbage never reaches the database.
func ValidAccess(secret string) error {
	if len(secret) != accessLength || !IsAccess(secret) {
		return ErrInvalidAccess
	}

	if kind := secret[len(AccessPrefix) : len(AccessPrefix)+4]; kind != AccessPersonal+"_" && kind != AccessService+"_" {
		return ErrInvalidAccess
	}

	body := secret[:accessLength-8]

	if subtle.ConstantTimeCompare([]byte(checksum(body)), []byte(secret[accessLength-8:])) != 1 {
		return ErrInvalidAccess
	}

	return nil
}

// HashAccess returns the hex encoded sha256 of the token, the only form in
// which it is stored. The token has 256 bits of randomness, a fast hash is
// enough and keeps the lookup by hash possible.
func HashAccess(secret string) string {
	sum := sha256.Sum256([]byte(secret))

	return hex.EncodeToString(sum[:])
}

// SameHash compares two hashes in constant time.
func SameHash(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
