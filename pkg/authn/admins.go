package authn

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/gobwas/glob"
)

// AdminRule names who is a platform admin. A rule with a connector applies
// only to the logins of that provider.
type AdminRule struct {
	// Connector limits the rule to one provider, empty applies to all.
	Connector string
	// Subjects are issuer subjects.
	Subjects []string
	// Usernames are login names.
	Usernames []string
	// Emails are addresses, globs are allowed.
	Emails []string
	// Groups whose members are admins.
	Groups []string
}

// Admins is the set of rules, an identity is admin if one of them matches.
type Admins []AdminRule

// Match reports whether the claims make their user a platform admin. An
// address only counts when the issuer verified it.
func (a Admins) Match(c *Claims) bool {
	for _, rule := range a {
		if rule.Connector != "" && rule.Connector != c.Connector {
			continue
		}

		if slices.Contains(rule.Subjects, c.Subject) && c.Subject != "" {
			return true
		}

		if c.Username != "" && slices.Contains(rule.Usernames, c.Username) {
			return true
		}

		if c.HasGroup(rule.Groups...) {
			return true
		}

		if c.Email == "" || !c.EmailVerified {
			continue
		}

		for _, pattern := range rule.Emails {
			g, err := glob.Compile(strings.ToLower(pattern))

			if err != nil {
				slog.Error(
					"Failed to compile admin email glob",
					slog.String("glob", pattern),
				)

				continue
			}

			if g.Match(c.Email) {
				return true
			}
		}
	}

	return false
}
