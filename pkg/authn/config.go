package authn

import (
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/kleister/kleister-api/pkg/config"
)

// WebClientID is the id of the public client of the web interface at the
// embedded issuer.
const WebClientID = "web"

// WebScopes are the scopes the web interface asks for.
var WebScopes = []string{"openid", "profile", "email", "groups", "offline_access"}

// Issuer is an OpenID Connect issuer users sign in at.
type Issuer struct {
	// Name of the provider, the connector of its logins.
	Name string
	// Display is the text of the login button.
	Display string
	// Icon of the login button.
	Icon string
	// URL of the issuer.
	URL string
	// ClientID is the public client id of the web interface, tokens issued
	// for it are accepted.
	ClientID string
	// Scopes the web interface requests.
	Scopes []string
	// Mapping of the claims of its tokens.
	Mapping Mapping
}

// DexIssuerURL is the issuer of the embedded Dex, below the public URL of the
// server and its root path.
func DexIssuerURL(cfg *config.Config) string {
	return strings.TrimRight(cfg.Server.Host, "/") + strings.TrimRight(path.Join("/", cfg.Server.Root, "dex"), "/")
}

// Issuers lists the issuers of the configuration: the embedded Dex, or the
// external providers that speak OpenID Connect.
func Issuers(cfg *config.Config) ([]Issuer, error) {
	if cfg.Auth.Mode == config.AuthModeEmbedded {
		return []Issuer{{
			Name:     "dex",
			Display:  "Sign in",
			URL:      DexIssuerURL(cfg),
			ClientID: WebClientID,
			Scopes:   WebScopes,
		}}, nil
	}

	result := []Issuer{}

	for _, p := range cfg.Auth.Providers {
		issuer := p.Endpoints.Issuer

		switch p.Driver {
		case "oidc":
		case "entraid":
			if issuer == "" {
				issuer = "https://login.microsoftonline.com/" + p.Tenant + "/v2.0"
			}
		default:
			return nil, fmt.Errorf("auth.providers %s: the driver %s needs auth.mode=embedded, it does not speak OpenID Connect", p.Name, p.Driver)
		}

		scopes := p.Scopes

		if len(scopes) == 0 {
			scopes = []string{"openid", "profile", "email"}
		}

		result = append(result, Issuer{
			Name:     p.Name,
			Display:  p.Display,
			Icon:     p.Icon,
			URL:      issuer,
			ClientID: p.ClientID,
			Scopes:   scopes,
			Mapping: Mapping{
				Username: p.Mappings.Login,
				Name:     p.Mappings.Name,
				Email:    p.Mappings.Email,
				Groups:   p.Mappings.Role,
			},
		})
	}

	return result, nil
}

// AdminsFrom builds the admin rules: the global ones of admin.* and the ones
// of a provider, which apply to the logins of that provider only.
func AdminsFrom(cfg *config.Config) Admins {
	rules := Admins{{
		Subjects: cfg.Admin.Subjects,
		Emails:   cfg.Admin.Emails,
		Groups:   cfg.Admin.Groups,
	}}

	for _, p := range cfg.Auth.Providers {
		rules = append(rules, AdminRule{
			Connector: p.Name,
			Usernames: p.Admins.Users,
			Emails:    p.Admins.Emails,
			Groups:    p.Admins.Roles,
		})
	}

	return rules
}

// New builds the authenticator of the issuers. The client reaches them, nil
// uses the default one.
func New(issuers []Issuer, client *http.Client) (*Authenticator, error) {
	verifiers := make([]*Verifier, 0, len(issuers))

	for _, issuer := range issuers {
		v, err := NewVerifier(Options{
			Issuer:    issuer.URL,
			Audiences: []string{issuer.ClientID},
			Mapping:   issuer.Mapping,
			Connector: issuer.Name,
			Client:    client,
		})

		if err != nil {
			return nil, fmt.Errorf("issuer %s: %w", issuer.Name, err)
		}

		verifiers = append(verifiers, v)
	}

	return NewAuthenticator(verifiers...)
}
