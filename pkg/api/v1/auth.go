package v1

import (
	"net/http"

	"github.com/go-chi/render"
)

// ShowAuthConfig implements the v1.ServerInterface.
func (a *API) ShowAuthConfig(w http.ResponseWriter, r *http.Request) {
	issuers := make([]AuthIssuer, 0, len(a.issuers))

	for _, issuer := range a.issuers {
		item := AuthIssuer{
			Name:     issuer.Name,
			Issuer:   issuer.URL,
			ClientId: issuer.ClientID,
			Scopes:   ToPtr(issuer.Scopes),
		}

		if issuer.Display != "" {
			item.Display = ToPtr(issuer.Display)
		}

		if issuer.Icon != "" {
			item.Icon = ToPtr(issuer.Icon)
		}

		issuers = append(issuers, item)
	}

	render.JSON(w, r, AuthConfigResponse(AuthConfig{Issuers: issuers}))
}
