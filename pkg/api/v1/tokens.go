package v1

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/kleister/kleister-api/pkg/validate"
	"github.com/go-chi/render"
)

// ListProfileTokens implements the v1.ServerInterface.
func (a *API) ListProfileTokens(w http.ResponseWriter, r *http.Request) {
	a.listTokens(w, r, current.GetUser(r.Context()), "ListProfileTokens")
}

// CreateProfileToken implements the v1.ServerInterface.
func (a *API) CreateProfileToken(w http.ResponseWriter, r *http.Request) {
	a.createToken(w, r, current.GetUser(r.Context()), "CreateProfileToken")
}

// DeleteProfileToken implements the v1.ServerInterface.
func (a *API) DeleteProfileToken(w http.ResponseWriter, r *http.Request, tokenID TokenID) {
	a.revokeToken(w, r, current.GetUser(r.Context()), tokenID, "DeleteProfileToken")
}

// ListServiceAccountTokens implements the v1.ServerInterface.
func (a *API) ListServiceAccountTokens(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	a.listTokens(w, r, a.ServiceAccountFromContext(r.Context()), "ListServiceAccountTokens")
}

// CreateServiceAccountToken implements the v1.ServerInterface.
func (a *API) CreateServiceAccountToken(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	a.createToken(w, r, a.ServiceAccountFromContext(r.Context()), "CreateServiceAccountToken")
}

// DeleteServiceAccountToken implements the v1.ServerInterface.
func (a *API) DeleteServiceAccountToken(w http.ResponseWriter, r *http.Request, _ ServiceAccountID, tokenID TokenID) {
	a.revokeToken(w, r, a.ServiceAccountFromContext(r.Context()), tokenID, "DeleteServiceAccountToken")
}

func (a *API) listTokens(w http.ResponseWriter, r *http.Request, owner *model.User, action string) {
	records, err := a.storage.Tokens.List(r.Context(), owner)

	if err != nil {
		slog.Error(
			"Failed to load tokens",
			slog.Any("error", err),
			slog.String("action", action),
			slog.String("owner", owner.ID),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load tokens"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]AccessToken, len(records))

	for id, record := range records {
		payload[id] = convertAccessToken(record)
	}

	render.JSON(w, r, AccessTokensResponse{
		Tokens: payload,
	})
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request, owner *model.User, action string) {
	body := &CreateAccessTokenBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	var expires time.Time

	if body.ExpiresAt != nil {
		expires = FromPtr(body.ExpiresAt)
	}

	scope := ""

	if body.Scope != nil {
		scope = string(FromPtr(body.Scope))
	}

	record, secret, err := a.storage.WithPrincipal(
		current.GetUser(r.Context()),
	).Tokens.Issue(
		r.Context(),
		owner,
		body.Name,
		scope,
		expires,
		a.config.Auth.Token.MaxLifetime,
	)

	if err != nil {
		var invalid validate.Errors

		if errors.As(err, &invalid) {
			validations := make([]Validation, 0)

			for _, verr := range invalid.Errors {
				validations = append(validations, Validation{
					Field:   ToPtr(verr.Field),
					Message: ToPtr(verr.Error.Error()),
				})
			}

			a.RenderNotify(w, r, Notification{
				Status:  ToPtr(http.StatusUnprocessableEntity),
				Message: ToPtr("Failed to validate token"),
				Errors:  ToPtr(validations),
			})

			return
		}

		slog.Error(
			"Failed to create token",
			slog.Any("error", err),
			slog.String("action", action),
			slog.String("owner", owner.ID),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to create token"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	// The secret is in this response and nowhere else, not in a log either.
	slog.Info(
		"Created access token",
		slog.String("action", action),
		slog.String("owner", owner.ID),
		slog.String("token", record.ID),
	)

	w.Header().Set("Cache-Control", "no-store")

	render.JSON(w, r, AccessTokenCreatedResponse(convertAccessTokenCreated(record, secret)))
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request, owner *model.User, id string, action string) {
	if err := a.storage.Tokens.Revoke(r.Context(), owner, id); err != nil {
		if errors.Is(err, store.ErrTokenNotFound) {
			a.RenderNotify(w, r, Notification{
				Message: ToPtr("Failed to find token"),
				Status:  ToPtr(http.StatusNotFound),
			})

			return
		}

		slog.Error(
			"Failed to revoke token",
			slog.Any("error", err),
			slog.String("action", action),
			slog.String("owner", owner.ID),
			slog.String("token", id),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to revoke token"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Successfully revoked token"),
		Status:  ToPtr(http.StatusOK),
	})
}

func convertAccessToken(record *model.UserToken) AccessToken {
	return AccessToken{
		ID:         record.ID,
		Name:       record.Name,
		Prefix:     record.Prefix,
		Scope:      AccessTokenScope(record.Scope),
		ExpiresAt:  record.ExpiresAt,
		LastUsedAt: record.LastUsed,
		CreatedAt:  record.CreatedAt,
	}
}

func convertAccessTokenCreated(record *model.UserToken, secret string) AccessTokenCreated {
	return AccessTokenCreated{
		ID:         record.ID,
		Name:       record.Name,
		Prefix:     record.Prefix,
		Scope:      AccessTokenCreatedScope(record.Scope),
		ExpiresAt:  record.ExpiresAt,
		LastUsedAt: record.LastUsed,
		CreatedAt:  record.CreatedAt,
		Token:      secret,
	}
}
