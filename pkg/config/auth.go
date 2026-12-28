package config

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// AuthEndpoints defines the endpoints of a provider.
type AuthEndpoints struct {
	// Issuer URL of an OpenID Connect provider, its discovery document gives the rest.
	Issuer string `mapstructure:"issuer"`
	// Authorization endpoint of an OAuth2 provider.
	Auth string `mapstructure:"auth"`
	// Token endpoint of an OAuth2 provider.
	Token string `mapstructure:"token"`
	// Profile endpoint of an OAuth2 provider.
	Profile string `mapstructure:"profile"`
	// Endpoint of the e-mail addresses of an OAuth2 provider.
	Email string `mapstructure:"email"`
}

// AuthMappings defines which claim of the profile holds which attribute of a user.
type AuthMappings struct {
	// Claim that holds the login name.
	Login string `mapstructure:"login"`
	// Claim that holds the display name.
	Name string `mapstructure:"name"`
	// Claim that holds the e-mail address.
	Email string `mapstructure:"email"`
	// Claim that holds the roles or groups.
	Role string `mapstructure:"role"`
}

// AuthAdmins defines who a provider promotes to a platform admin.
type AuthAdmins struct {
	// Login names of admins.
	Users []string `mapstructure:"users"`
	// E-mail addresses of admins, globs are allowed.
	Emails []string `mapstructure:"emails"`
	// Roles whose members are admins.
	Roles []string `mapstructure:"roles"`
}

// AuthProvider defines a single external login provider.
type AuthProvider struct {
	// Driver of the provider.
	Driver string `mapstructure:"driver" jsonschema:"enum=oidc,enum=entraid,enum=google,enum=github,enum=gitea,enum=gitlab"`
	// Unique name of the provider, part of the URLs of the login.
	Name string `mapstructure:"name"`
	// Text of the login button.
	Display string `mapstructure:"display"`
	// Icon of the login button.
	Icon string `mapstructure:"icon"`
	// Client id, accepts file:// and base64://.
	ClientID string `mapstructure:"client_id"`
	// Client secret, accepts file:// and base64://.
	ClientSecret string `mapstructure:"client_secret"`
	// Tenant id, only for the driver entraid.
	Tenant string `mapstructure:"tenant"`
	// Scopes to request, empty uses the ones of the driver.
	Scopes []string `mapstructure:"scopes"`
	// Endpoints of the provider.
	Endpoints AuthEndpoints `mapstructure:"endpoints"`
	// Mapping of the claims to the attributes of a user.
	Mappings AuthMappings `mapstructure:"mappings"`
	// Users that are promoted to platform admin.
	Admins AuthAdmins `mapstructure:"admins"`
}

// AuthDexConnector defines an upstream login of the embedded Dex in the shape
// of Dex, see its documentation of connectors for the config of a type.
type AuthDexConnector struct {
	// Type of the connector, for example github, gitlab, ldap or oidc.
	Type string `mapstructure:"type"`
	// Unique id of the connector.
	ID string `mapstructure:"id"`
	// Text of the login button.
	Name string `mapstructure:"name"`
	// Config of the connector as Dex defines it, secrets as file:// references where Dex supports them.
	Config map[string]any `mapstructure:"config"`
}

// AuthConfig defines the optional file that auth.config points to. Its entries
// are appended to the ones of the main configuration.
type AuthConfig struct {
	// Providers that can be used to log in, appended to auth.providers.
	Providers []AuthProvider `mapstructure:"providers"`
	// Connectors of the embedded Dex, appended to auth.dex.connectors.
	Connectors []AuthDexConnector `mapstructure:"connectors"`
}

// Auth defines the authentication configuration. Mode embedded runs Dex in
// the process, mode external uses the providers.
type Auth struct {
	// Embedded Dex in the process or an external OIDC issuer.
	Mode string `mapstructure:"mode" jsonschema:"enum=embedded,enum=external"`
	// Create users at first login or accept only pre-provisioned ones.
	Provision string `mapstructure:"provision" jsonschema:"enum=allow,enum=require-preprovisioned"`
	// Ordered claims that link a login to a user.
	LinkBy []string `mapstructure:"link_by" jsonschema:"enum=sub,enum=email,enum=username,enum=upn"`
	// Optional file with the root keys providers and connectors, whose entries are appended to the ones below: a path, file:///path or base64://content.
	Config string `mapstructure:"config"`
	// External OpenID Connect providers, all active at the same time, required with mode external unless auth.config provides them.
	Providers []AuthProvider `mapstructure:"providers"`
	// Settings of the embedded Dex.
	Dex AuthDex `mapstructure:"dex"`
	// Personal and service account access tokens.
	Token AuthToken `mapstructure:"token"`
}

// AuthToken defines the access tokens (klt_), the ones of users and the ones of
// service accounts.
type AuthToken struct {
	// Longest lifetime of an access token, a token without an expiry gets this one.
	MaxLifetime time.Duration `mapstructure:"max_lifetime"`
}

// AuthDex defines the embedded Dex.
type AuthDex struct {
	// Upstream logins of the embedded Dex.
	Connectors []AuthDexConnector `mapstructure:"connectors"`
	// Where Dex keeps its state.
	Storage AuthDexStorage `mapstructure:"storage"`
	// Read-only users seeded for development.
	StaticUsers []AuthDexUser `mapstructure:"static_users"`
	// Offer local users through the password connector of Dex.
	LocalUsers bool `mapstructure:"local_users"`
	// Development mode of Dex, never in production.
	Development bool `mapstructure:"development"`
	// Look of the login pages.
	Theme AuthDexTheme `mapstructure:"theme"`
	// Lifetime of the sessions of the embedded Dex, an external issuer decides on its own.
	Expiry AuthDexExpiry `mapstructure:"expiry"`
}

// AuthDexExpiry defines how long a browser session lasts. It only applies to
// the embedded Dex, with auth.mode external the issuer decides.
type AuthDexExpiry struct {
	// Validity of an id token, the browser renews it before it ends. Ignored with auth.mode external.
	IDTokens time.Duration `mapstructure:"id_tokens"`
	// A refresh token that was not used for this long ends the session. Ignored with auth.mode external.
	RefreshIdle time.Duration `mapstructure:"refresh_idle"`
	// A refresh token ends the session at the latest after this long, however often it is used. Ignored with auth.mode external.
	RefreshAbsolute time.Duration `mapstructure:"refresh_absolute"`
}

// AuthDexStorage defines where Dex keeps its state, empty driver uses the
// main database.
type AuthDexStorage struct {
	// Storage driver of Dex, empty uses the main database.
	Driver string `mapstructure:"driver"`
	// Storage host of Dex.
	Address string `mapstructure:"address"`
	// Storage port of Dex.
	Port string `mapstructure:"port"`
	// Storage user of Dex.
	Username string `mapstructure:"username"`
	// Storage password of Dex.
	Password string `mapstructure:"password" secret:"true"`
	// Storage name of Dex.
	Name string `mapstructure:"name"`
	// Additional storage options as key and value.
	Options map[string]string `mapstructure:"options"`
}

// AuthDexUser defines a read-only user seeded from the config, for
// development. Hash is a bcrypt hash, never a plain password.
type AuthDexUser struct {
	// Stable identifier of the user, generated from the username when empty.
	ID string `mapstructure:"id"`
	// Username.
	Username string `mapstructure:"username"`
	// E-mail.
	Email string `mapstructure:"email"`
	// bcrypt hash of the password.
	Hash string `mapstructure:"hash"`
}

// AuthDexTheme defines the look of the Dex login pages.
type AuthDexTheme struct {
	// Name of the theme.
	Name string `mapstructure:"name"`
	// URL of the logo.
	Logo string `mapstructure:"logo"`
	// URL of the favicon.
	Favicon string `mapstructure:"favicon"`
}

// LinkOrder returns the ordered claims used to link a login to a user
// record. Without an explicit list the default is email for embedded Dex,
// whose subject is opaque, and sub then email for an external issuer.
func (a Auth) LinkOrder() []string {
	if len(a.LinkBy) > 0 {
		return a.LinkBy
	}

	if a.Mode == "external" {
		return []string{"sub", "email"}
	}

	return []string{"email"}
}

// MergeAuthFile appends the providers and connectors of the file that
// auth.config points to, if there is one, to the inline ones, then resolves
// the file:// and base64:// references of the credentials of all of them.
// auth.config is a path, file:///path or base64://content, the content is YAML
// or JSON with the root keys providers and connectors. Call it once after
// loading and before Validate.
func (c *Config) MergeAuthFile() error {
	if raw := c.Auth.Config; raw != "" {
		var (
			body []byte
			err  error
		)

		if strings.HasPrefix(raw, "file://") || strings.HasPrefix(raw, "base64://") {
			var content string

			if content, err = value(raw); err != nil {
				return fmt.Errorf("auth.config: %w", err)
			}

			body = []byte(content)
		} else if body, err = os.ReadFile(raw); err != nil {
			return fmt.Errorf("auth.config: failed to read the file: %w", err)
		}

		// JSON is YAML, one parser reads both.
		v := viper.New()
		v.SetConfigType("yaml")

		if err := v.ReadConfig(bytes.NewReader(body)); err != nil {
			return fmt.Errorf("auth.config: failed to parse the content: %w", err)
		}

		file := &AuthConfig{}

		if err := v.Unmarshal(file, DecodeOption()); err != nil {
			return fmt.Errorf("auth.config: failed to decode the content: %w", err)
		}

		c.Auth.Providers = append(c.Auth.Providers, file.Providers...)
		c.Auth.Dex.Connectors = append(c.Auth.Dex.Connectors, file.Connectors...)
	}

	return c.resolveAuth()
}

// resolveAuth resolves the references of the credentials of the providers and
// of the string values in the config of the Dex connectors. The errors name the
// key, never the value.
func (c *Config) resolveAuth() error {
	var errs []string

	for i := range c.Auth.Providers {
		p := &c.Auth.Providers[i]

		for name, ref := range map[string]*string{
			"client_id":     &p.ClientID,
			"client_secret": &p.ClientSecret,
		} {
			resolved, err := value(*ref)

			if err != nil {
				errs = append(errs, fmt.Sprintf("auth.providers[%d].%s: %v", i, name, err))
				continue
			}

			*ref = resolved
		}
	}

	for i := range c.Auth.Dex.Connectors {
		resolveMap(c.Auth.Dex.Connectors[i].Config, fmt.Sprintf("auth.dex.connectors[%d].config", i), &errs)
	}

	if len(errs) > 0 {
		slices.Sort(errs)

		return fmt.Errorf("failed to resolve credentials: %s", strings.Join(errs, "; "))
	}

	return nil
}

// resolveMap resolves the strings of a nested value in place.
func resolveMap(m map[string]any, prefix string, errs *[]string) {
	for key, val := range m {
		m[key] = resolveAny(val, prefix+"."+key, errs)
	}
}

func resolveAny(val any, key string, errs *[]string) any {
	switch typed := val.(type) {
	case string:
		resolved, err := value(typed)

		if err != nil {
			*errs = append(*errs, fmt.Sprintf("%s: %v", key, err))

			return typed
		}

		return resolved
	case map[string]any:
		resolveMap(typed, key, errs)
	case []any:
		for i := range typed {
			typed[i] = resolveAny(typed[i], fmt.Sprintf("%s[%d]", key, i), errs)
		}
	}

	return val
}
