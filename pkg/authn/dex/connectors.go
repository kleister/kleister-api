package dex

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/dexidp/dex/storage"
	"github.com/kleister/kleister-api/pkg/config"
)

// Connectors maps the providers and the connectors of the configuration onto
// the connectors of Dex. A provider becomes the connector of its name:
//
//	oidc (keycloak, authentik, kanidm, ...)  oidc
//	entraid                                  microsoft
//	github, gitlab, gitea, google            the connector of the same name
//
// The connectors of auth.dex.connectors are passed on as they are.
func Connectors(cfg *config.Config, issuer string) ([]storage.Connector, error) {
	result := []storage.Connector{}

	for _, p := range cfg.Auth.Providers {
		body, kind, err := providerConfig(p, issuer+"/callback")

		if err != nil {
			return nil, fmt.Errorf("auth.providers %s: %w", p.Name, err)
		}

		data, err := json.Marshal(body)

		if err != nil {
			return nil, err
		}

		name := p.Display

		if name == "" {
			name = p.Name
		}

		result = append(result, storage.Connector{ID: p.Name, Type: kind, Name: name, Config: data})
	}

	for _, c := range cfg.Auth.Dex.Connectors {
		data, err := json.Marshal(c.Config)

		if err != nil {
			return nil, fmt.Errorf("auth.dex.connectors %s: %w", c.ID, err)
		}

		result = append(result, storage.Connector{ID: c.ID, Type: c.Type, Name: c.Name, Config: data})
	}

	return result, nil
}

// baseURL is the scheme and host of an endpoint of a self hosted provider.
func baseURL(endpoint string) string {
	u, err := url.Parse(endpoint)

	if err != nil || u.Host == "" {
		return ""
	}

	return u.Scheme + "://" + u.Host
}

func providerConfig(p config.AuthProvider, redirect string) (map[string]any, string, error) {
	body := map[string]any{
		"clientID":     p.ClientID,
		"clientSecret": p.ClientSecret,
		"redirectURI":  redirect,
	}

	switch p.Driver {
	case "oidc":
		if p.Endpoints.Issuer == "" {
			return nil, "", fmt.Errorf("endpoints.issuer is required")
		}

		body["issuer"] = p.Endpoints.Issuer

		if len(p.Scopes) > 0 {
			body["scopes"] = p.Scopes
		}

		mapping := map[string]string{}

		if p.Mappings.Login != "" {
			mapping["preferred_username"] = p.Mappings.Login
		}

		if p.Mappings.Email != "" {
			mapping["email"] = p.Mappings.Email
		}

		if p.Mappings.Role != "" {
			mapping["groups"] = p.Mappings.Role
		}

		if len(mapping) > 0 {
			body["claimMapping"] = mapping
		}

		return body, "oidc", nil
	case "entraid":
		if p.Tenant == "" {
			return nil, "", fmt.Errorf("tenant is required")
		}

		body["tenant"] = p.Tenant

		return body, "microsoft", nil
	case "github":
		return body, "github", nil
	case "google":
		return body, "google", nil
	case "gitlab":
		if host := baseURL(p.Endpoints.Auth); host != "" {
			body["baseURL"] = host
		}

		return body, "gitlab", nil
	case "gitea":
		host := baseURL(p.Endpoints.Auth)

		if host == "" {
			return nil, "", fmt.Errorf("endpoints.auth is required to find the Gitea instance")
		}

		body["baseURL"] = host

		return body, "gitea", nil
	}

	return nil, "", fmt.Errorf("the driver %q cannot be mapped to a connector", strings.ToLower(p.Driver))
}
