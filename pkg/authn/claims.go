package authn

import (
	"slices"
	"strings"
)

// Mapping names the claims of a token that hold the attributes of a user. An
// empty name takes the default.
type Mapping struct {
	// Username claim, preferred_username by default.
	Username string
	// Name claim, name by default.
	Name string
	// Email claim, email by default.
	Email string
	// Groups claim, groups by default.
	Groups string
}

func (m Mapping) withDefaults() Mapping {
	if m.Username == "" {
		m.Username = "preferred_username"
	}

	if m.Name == "" {
		m.Name = "name"
	}

	if m.Email == "" {
		m.Email = "email"
	}

	if m.Groups == "" {
		m.Groups = "groups"
	}

	return m
}

// Claims are the verified attributes of a token of an issuer.
type Claims struct {
	// Issuer that signed the token.
	Issuer string
	// Subject is the stable id of the user at the issuer.
	Subject string
	// Username as the issuer calls the user, may be empty.
	Username string
	// Name is the display name, may be empty.
	Name string
	// Email address, may be empty.
	Email string
	// EmailVerified is true when the issuer vouches for the address.
	EmailVerified bool
	// Groups the issuer puts the user into.
	Groups []string
	// Connector is the upstream login the issuer federated, empty if unknown.
	Connector string
	// Expiry of the token.
	Expiry int64
}

// HasGroup reports whether the user is in one of the groups.
func (c *Claims) HasGroup(groups ...string) bool {
	for _, group := range groups {
		if slices.Contains(c.Groups, group) {
			return true
		}
	}

	return false
}

func stringClaim(raw map[string]any, name string) string {
	if value, ok := raw[name].(string); ok {
		return strings.TrimSpace(value)
	}

	return ""
}

func boolClaim(raw map[string]any, name string) bool {
	switch value := raw[name].(type) {
	case bool:
		return value
	case string:
		return value == "true"
	}

	return false
}

func listClaim(raw map[string]any, name string) []string {
	switch value := raw[name].(type) {
	case []any:
		result := make([]string, 0, len(value))

		for _, item := range value {
			if text, ok := item.(string); ok && text != "" {
				result = append(result, text)
			}
		}

		return result
	case string:
		if value != "" {
			return []string{value}
		}
	}

	return nil
}
