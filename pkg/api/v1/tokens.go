package v1

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/render"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/kleister/kleister-api/pkg/validate"
)

// refuseToken answers 403 and returns true when the request was authenticated
// with an access token: a token never manages tokens, so a leaked one cannot
// outlive its revocation or mint a successor.
func (a *API) refuseToken(w http.ResponseWriter, r *http.Request) bool {
	if current.GetToken(r.Context()) == nil {
		return false
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Access tokens cannot manage access tokens"),
		Status:  ToPtr(http.StatusForbidden),
	})

	return true
}

// renderValidation answers a validation failure of the store with 422 and
// returns true, false for any other error.
func (a *API) renderValidation(w http.ResponseWriter, r *http.Request, err error, subject string) bool {
	var v validate.Errors

	if !errors.As(err, &v) {
		return false
	}

	errs := make([]Validation, 0, len(v.Errors))

	for _, verr := range v.Errors {
		errs = append(errs, Validation{
			Field:   ToPtr(verr.Field),
			Message: ToPtr(verr.Error.Error()),
		})
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Failed to validate " + subject),
		Status:  ToPtr(http.StatusUnprocessableEntity),
		Errors:  ToPtr(errs),
	})

	return true
}

// ListProfileTokens implements the v1.ServerInterface.
func (a *API) ListProfileTokens(w http.ResponseWriter, r *http.Request) {
	a.listTokens(w, r, current.GetUser(r.Context()), "ListProfileTokens")
}

// CreateProfileToken implements the v1.ServerInterface.
func (a *API) CreateProfileToken(w http.ResponseWriter, r *http.Request) {
	if a.refuseToken(w, r) {
		return
	}

	a.createToken(w, r, current.GetUser(r.Context()), "CreateProfileToken")
}

// DeleteProfileToken implements the v1.ServerInterface.
func (a *API) DeleteProfileToken(w http.ResponseWriter, r *http.Request, tokenID AccessTokenID) {
	if a.refuseToken(w, r) {
		return
	}

	a.revokeToken(w, r, current.GetUser(r.Context()), tokenID, "DeleteProfileToken")
}

// ListServiceAccountTokens implements the v1.ServerInterface.
func (a *API) ListServiceAccountTokens(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	a.listTokens(w, r, a.ServiceAccountFromContext(r.Context()), "ListServiceAccountTokens")
}

// CreateServiceAccountToken implements the v1.ServerInterface.
func (a *API) CreateServiceAccountToken(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	if a.refuseToken(w, r) {
		return
	}

	a.createToken(w, r, a.ServiceAccountFromContext(r.Context()), "CreateServiceAccountToken")
}

// DeleteServiceAccountToken implements the v1.ServerInterface.
func (a *API) DeleteServiceAccountToken(w http.ResponseWriter, r *http.Request, _ ServiceAccountID, tokenID AccessTokenID) {
	if a.refuseToken(w, r) {
		return
	}

	a.revokeToken(w, r, a.ServiceAccountFromContext(r.Context()), tokenID, "DeleteServiceAccountToken")
}

func (a *API) listTokens(w http.ResponseWriter, r *http.Request, owner *model.User, action string) {
	records, err := a.storage.Tokens.List(r.Context(), owner.ID)

	if err != nil {
		slog.Error(
			"Failed to load access tokens",
			slog.Any("error", err),
			slog.String("action", action),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load access tokens"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]AccessToken, len(records))

	for id, record := range records {
		payload[id] = a.convertAccessToken(record)
	}

	render.JSON(w, r, AccessTokensResponse(payload))
}

func (a *API) createToken(w http.ResponseWriter, r *http.Request, owner *model.User, action string) {
	body := &CreateAccessTokenBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		slog.Error(
			"Failed to decode request body",
			slog.Any("error", err),
			slog.String("action", action),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	params := store.CreateParams{
		Name:      body.Name,
		ExpiresAt: FromPtr(body.ExpiresAt),

		MaxLifetime: a.config.Auth.Token.MaxLifetime,
	}

	if body.Scope != nil {
		params.Scope = string(*body.Scope)
	}

	record, secret, err := a.storage.Tokens.Create(r.Context(), owner, params)

	if err != nil {
		if a.renderValidation(w, r, err, "access token") {
			return
		}

		slog.Error(
			"Failed to create access token",
			slog.Any("error", err),
			slog.String("action", action),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to create access token"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	// The secret is in this response and nowhere else, not in the logs either.
	result := a.convertCreatedAccessToken(record)
	result.Token = ToPtr(secret)

	render.JSON(w, r, CreatedAccessTokenResponse(result))
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request, owner *model.User, tokenID string, action string) {
	if err := a.storage.Tokens.Revoke(r.Context(), owner.ID, tokenID); err != nil {
		if errors.Is(err, store.ErrTokenNotFound) {
			a.RenderNotify(w, r, Notification{
				Message: ToPtr("Failed to find access token"),
				Status:  ToPtr(http.StatusNotFound),
			})

			return
		}

		slog.Error(
			"Failed to revoke access token",
			slog.Any("error", err),
			slog.String("action", action),
			slog.String("token", tokenID),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to revoke access token"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Successfully revoked access token"),
		Status:  ToPtr(http.StatusOK),
	})
}

// ListServiceAccounts implements the v1.ServerInterface.
func (a *API) ListServiceAccounts(w http.ResponseWriter, r *http.Request, params ListServiceAccountsParams) {
	sort, limit, offset, search := toPageParams(
		params.Sort,
		params.Limit,
		params.Offset,
		params.Search,
	)

	order := ""

	if params.Order != nil {
		order = string(*params.Order)
	}

	records, count, err := a.storage.ServiceAccounts.List(
		r.Context(),
		model.ListParams{
			Sort:   sort,
			Order:  order,
			Limit:  limit,
			Offset: offset,
			Search: search,
		},
	)

	if err != nil {
		slog.Error(
			"Failed to load service accounts",
			slog.Any("error", err),
			slog.String("action", "ListServiceAccounts"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to load service accounts"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	payload := make([]ServiceAccount, len(records))

	for id, record := range records {
		payload[id] = a.convertServiceAccount(record)
	}

	render.JSON(w, r, ServiceAccountsResponse{
		Total:           count,
		Limit:           limit,
		Offset:          offset,
		ServiceAccounts: payload,
	})
}

// CreateServiceAccount implements the v1.ServerInterface.
func (a *API) CreateServiceAccount(w http.ResponseWriter, r *http.Request) {
	body := &CreateServiceAccountBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		slog.Error(
			"Failed to decode request body",
			slog.Any("error", err),
			slog.String("action", "CreateServiceAccount"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	record := &model.User{
		Username: body.Username,
		Fullname: FromPtr(body.Fullname),
	}

	if err := a.storage.ServiceAccounts.Create(r.Context(), record); err != nil {
		if a.renderValidation(w, r, err, "service account") {
			return
		}

		slog.Error(
			"Failed to create service account",
			slog.Any("error", err),
			slog.String("action", "CreateServiceAccount"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to create service account"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	render.JSON(w, r, ServiceAccountResponse(
		a.convertServiceAccount(record),
	))
}

// UpdateServiceAccount implements the v1.ServerInterface.
func (a *API) UpdateServiceAccount(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	body := &UpdateServiceAccountBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		slog.Error(
			"Failed to decode request body",
			slog.Any("error", err),
			slog.String("action", "UpdateServiceAccount"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	record := a.ServiceAccountFromContext(r.Context())

	if body.Username != nil {
		record.Username = FromPtr(body.Username)
	}

	if body.Fullname != nil {
		record.Fullname = FromPtr(body.Fullname)
	}

	if body.Active != nil {
		record.Active = FromPtr(body.Active)
	}

	if err := a.storage.ServiceAccounts.Update(r.Context(), record); err != nil {
		if a.renderValidation(w, r, err, "service account") {
			return
		}

		slog.Error(
			"Failed to update service account",
			slog.Any("error", err),
			slog.String("action", "UpdateServiceAccount"),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to update service account"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	render.JSON(w, r, ServiceAccountResponse(
		a.convertServiceAccount(record),
	))
}

// DeleteServiceAccount implements the v1.ServerInterface.
func (a *API) DeleteServiceAccount(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	record := a.ServiceAccountFromContext(r.Context())

	if err := a.storage.ServiceAccounts.Delete(r.Context(), record.ID); err != nil {
		slog.Error(
			"Failed to delete service account",
			slog.Any("error", err),
			slog.String("action", "DeleteServiceAccount"),
			slog.String("service_account", record.ID),
		)

		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to delete service account"),
			Status:  ToPtr(http.StatusInternalServerError),
		})

		return
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Successfully deleted service account"),
		Status:  ToPtr(http.StatusOK),
	})
}

func (a *API) convertAccessToken(record *model.AccessToken) AccessToken {
	result := AccessToken{
		ID:        ToPtr(record.ID),
		Name:      ToPtr(record.Name),
		Kind:      ToPtr(AccessTokenKind(record.Kind)),
		Scope:     ToPtr(AccessTokenScope(record.Scope)),
		Hint:      ToPtr(record.Hint),
		CreatedAt: ToPtr(record.CreatedAt),
		UpdatedAt: ToPtr(record.UpdatedAt),
	}

	if !record.ExpiresAt.IsZero() {
		result.ExpiresAt = ToPtr(record.ExpiresAt)
	}

	if !record.LastUsedAt.IsZero() {
		result.LastUsedAt = ToPtr(record.LastUsedAt)
	}

	return result
}

func (a *API) convertCreatedAccessToken(record *model.AccessToken) CreatedAccessToken {
	token := a.convertAccessToken(record)

	return CreatedAccessToken{
		ID:         token.ID,
		Name:       token.Name,
		Kind:       ToPtr(CreatedAccessTokenKind(record.Kind)),
		Scope:      ToPtr(CreatedAccessTokenScope(record.Scope)),
		Hint:       token.Hint,
		ExpiresAt:  token.ExpiresAt,
		LastUsedAt: token.LastUsedAt,
		CreatedAt:  token.CreatedAt,
		UpdatedAt:  token.UpdatedAt,
	}
}

func (a *API) convertServiceAccount(record *model.User) ServiceAccount {
	return ServiceAccount{
		ID:        ToPtr(record.ID),
		Username:  ToPtr(record.Username),
		Fullname:  ToPtr(record.Fullname),
		Active:    ToPtr(record.Active),
		CreatedAt: ToPtr(record.CreatedAt),
		UpdatedAt: ToPtr(record.UpdatedAt),
	}
}
