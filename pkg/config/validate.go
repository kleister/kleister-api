package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Validate checks the combination of the configuration and returns one
// error per problem, so an operator sees everything at once. Problems of a
// replicated setup are only part of the result when Server.Strict is set, see
// ReplicaWarnings otherwise.
func (c *Config) Validate() error {
	var errs []error

	problem := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	oneOf := func(key, val string, allowed ...string) {
		if !slices.Contains(allowed, val) {
			problem("%s must be one of %s, got %q", key, strings.Join(allowed, ", "), val)
		}
	}

	if c.Server.Replicas < 1 {
		problem("server.replicas must be at least 1")
	}

	oneOf("auth.mode", c.Auth.Mode, AuthModeEmbedded, AuthModeExternal)
	oneOf("auth.provision", c.Auth.Provision, ProvisionAllow, ProvisionRequirePreprovisioned)

	for _, claim := range c.Auth.LinkBy {
		oneOf("auth.link_by", claim, "sub", "email", "username", "upn")
	}

	if c.Auth.Mode == AuthModeExternal && len(c.Auth.Providers) == 0 {
		problem("auth.providers needs at least one provider with auth.mode=external, inline or in the file of auth.config")
	}

	if c.Auth.Mode == AuthModeExternal {
		for i, p := range c.Auth.Providers {
			if p.Driver != "oidc" && p.Driver != "entraid" {
				problem("auth.providers[%d].driver %q does not speak OpenID Connect, use auth.mode=embedded, where Dex connects it", i, p.Driver)
			}
		}
	}

	if c.Auth.Mode == AuthModeEmbedded {
		if c.Server.Host == "" {
			problem("server.host is required with auth.mode=embedded, it is the base of the issuer")
		}

		for i, p := range c.Auth.Providers {
			if p.Driver == "gitea" && p.Endpoints.Auth == "" {
				problem("auth.providers[%d].endpoints.auth is required for the driver gitea to find the instance", i)
			}
		}
	}

	for _, msg := range validateProviders(c.Auth.Providers) {
		problem("%s", msg)
	}

	for _, msg := range validateConnectors(c.Auth.Dex.Connectors) {
		problem("%s", msg)
	}

	oneOf("authz.mode", c.Authz.Mode, AuthzModeEmbedded, AuthzModeExternal)

	if c.Authz.Mode == AuthzModeExternal && c.Authz.API == "" {
		problem("authz.api is required with authz.mode=external")
	}

	oneOf("queue.driver", c.Queue.Driver, QueueDriverEmbedded, QueueDriverNATS)
	oneOf("queue.embedded.store", c.Queue.Embedded.Store, QueueStoreFile, QueueStoreMemory)

	if c.Auth.Token.MaxLifetime <= 0 {
		problem("auth.token.max_lifetime must be positive")
	}

	if c.Auth.Dex.Expiry.IDTokens <= 0 {
		problem("auth.dex.expiry.id_tokens must be a positive duration")
	}

	if c.Auth.Dex.Expiry.RefreshIdle <= 0 {
		problem("auth.dex.expiry.refresh_idle must be a positive duration")
	}

	if c.Auth.Dex.Expiry.RefreshAbsolute <= 0 {
		problem("auth.dex.expiry.refresh_absolute must be a positive duration")
	}

	if c.Auth.Dex.Expiry.RefreshIdle > c.Auth.Dex.Expiry.RefreshAbsolute {
		problem("auth.dex.expiry.refresh_idle must not exceed auth.dex.expiry.refresh_absolute")
	}

	if c.Queue.DLQMaxAge <= 0 {
		problem("queue.dlq_max_age must be a positive duration")
	}

	if c.Queue.Driver == QueueDriverNATS {
		if c.Queue.Address == "" {
			problem("queue.address is required with queue.driver=%s", c.Queue.Driver)
		}
	}

	if c.Queue.Driver == QueueDriverEmbedded &&
		c.Queue.Embedded.Store == QueueStoreFile &&
		c.Queue.Embedded.Path == "" {
		problem("queue.embedded.path is required with queue.embedded.store=file")
	}

	if c.Tracing.SampleRatio < 0 || c.Tracing.SampleRatio > 1 {
		problem("tracing.sample_ratio must be from 0 to 1, got %v", c.Tracing.SampleRatio)
	}

	oneOf("upload.driver", c.Upload.Driver, "file", "s3")

	oneOf("ratelimit.driver", c.RateLimit.Driver, RateLimitDriverMemory, RateLimitDriverRedis)
	oneOf("ratelimit.fail", c.RateLimit.Fail, RateLimitFailOpen, RateLimitFailClosed)

	if c.RateLimit.Enabled && c.RateLimit.Driver == RateLimitDriverRedis && c.RateLimit.Address == "" {
		problem("ratelimit.address is required with ratelimit.driver=redis")
	}

	oneOf("admin.password_policy", c.Admin.PasswordPolicy, PasswordPolicyInitial, PasswordPolicyEnforce)

	if c.Admin.Create && c.Admin.PasswordPolicy == PasswordPolicyEnforce && c.Admin.Password == "" {
		problem("admin.password is required with admin.password_policy=enforce")
	}

	for _, locale := range c.I18n.Locales {
		oneOf("i18n.locales", locale, "en", "de")
	}

	if !slices.Contains(c.I18n.Locales, c.I18n.Default) {
		problem("i18n.default %q is not part of i18n.locales", c.I18n.Default)
	}

	c.validateProject(problem)

	if c.Server.Strict {
		for _, warning := range c.ReplicaWarnings() {
			errs = append(errs, errors.New(warning))
		}
	}

	return errors.Join(errs...)
}

// ReplicaWarnings lists the single-node components that are configured while
// more than one server replica is announced by Server.Replicas.
func (c *Config) ReplicaWarnings() []string {
	if c.Server.Replicas <= 1 {
		return nil
	}

	var result []string

	if c.Database.Driver == "sqlite3" {
		result = append(result, "database.driver=sqlite3 cannot be shared by server.replicas > 1")
	}

	if c.Authz.Mode == AuthzModeEmbedded && c.Authz.Resolve(c.Database).Driver == "sqlite3" {
		result = append(result, "the embedded authorization datastore on SQLite cannot be shared by server.replicas > 1")
	}

	if c.Auth.Mode == AuthModeEmbedded && c.Auth.Dex.Storage.Driver == "sqlite3" {
		result = append(result, "auth.dex.storage.driver=sqlite3 cannot be shared by server.replicas > 1")
	}

	if c.Queue.Driver == QueueDriverEmbedded {
		result = append(result, "queue.driver=embedded cannot be used with server.replicas > 1")
	}

	return result
}

// validateProviders checks the providers after the merge of the file of
// auth.config: unique names, a known driver and the credentials of a driver.
func validateProviders(providers []AuthProvider) []string {
	var problems []string

	seen := map[string]bool{}

	for i, p := range providers {
		switch {
		case p.Name == "":
			problems = append(problems, fmt.Sprintf("auth.providers[%d].name is required", i))
		case seen[p.Name]:
			problems = append(problems, fmt.Sprintf("auth.providers[%d].name %q is not unique", i, p.Name))
		}

		seen[p.Name] = true

		if !slices.Contains([]string{"oidc", "entraid", "google", "github", "gitea", "gitlab"}, p.Driver) {
			problems = append(problems, fmt.Sprintf("auth.providers[%d].driver %q is unknown", i, p.Driver))
		}

		if p.ClientID == "" || p.ClientSecret == "" {
			problems = append(problems, fmt.Sprintf("auth.providers[%d] needs client_id and client_secret", i))
		}

		if p.Driver == "oidc" && p.Endpoints.Issuer == "" {
			problems = append(problems, fmt.Sprintf("auth.providers[%d].endpoints.issuer is required for the driver oidc", i))
		}
	}

	return problems
}

// validateConnectors checks the Dex connectors after the merge: a type and a
// unique id each.
func validateConnectors(connectors []AuthDexConnector) []string {
	var problems []string

	seen := map[string]bool{}

	for i, cn := range connectors {
		switch {
		case cn.ID == "":
			problems = append(problems, fmt.Sprintf("auth.dex.connectors[%d].id is required", i))
		case seen[cn.ID]:
			problems = append(problems, fmt.Sprintf("auth.dex.connectors[%d].id %q is not unique", i, cn.ID))
		}

		seen[cn.ID] = true

		if cn.Type == "" {
			problems = append(problems, fmt.Sprintf("auth.dex.connectors[%d].type is required", i))
		}
	}

	return problems
}

// ValidateProviders checks a list of providers on its own, for the code that
// receives only the providers.
func ValidateProviders(providers []AuthProvider) error {
	if problems := validateProviders(providers); len(problems) > 0 {
		return fmt.Errorf("invalid providers: %s", strings.Join(problems, "; "))
	}

	return nil
}
