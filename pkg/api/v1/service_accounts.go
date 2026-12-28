package v1

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/render"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/validate"
)

// ListServiceAccounts implements the v1.ServerInterface.
func (a *API) ListServiceAccounts(w http.ResponseWriter, r *http.Request, params ListServiceAccountsParams) {
	ctx := r.Context()
	sort, limit, offset, search := toPageParams(params.Sort, params.Limit, params.Offset, params.Search)

	order := ""

	if params.Order != nil {
		order = string(FromPtr(params.Order))
	}

	records, count, err := a.storage.Users.ListServiceAccounts(
		ctx,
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
		payload[id] = convertServiceAccount(record)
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
	ctx := r.Context()
	body := &CreateServiceAccountBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	record, err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Users.CreateServiceAccount(
		ctx,
		body.Username,
		derefString(body.Fullname),
	)

	if err != nil {
		a.renderServiceAccountError(w, r, err, "CreateServiceAccount", "Failed to create service account")

		return
	}

	render.JSON(w, r, ServiceAccountResponse(convertServiceAccount(record)))
}

// UpdateServiceAccount implements the v1.ServerInterface.
func (a *API) UpdateServiceAccount(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	ctx := r.Context()
	body := &UpdateServiceAccountBody{}

	if err := json.NewDecoder(r.Body).Decode(body); err != nil {
		a.RenderNotify(w, r, Notification{
			Message: ToPtr("Failed to decode request"),
			Status:  ToPtr(http.StatusBadRequest),
		})

		return
	}

	incoming := a.ServiceAccountFromContext(ctx)

	if body.Fullname != nil {
		incoming.Fullname = FromPtr(body.Fullname)
	}

	if body.Active != nil {
		incoming.Active = FromPtr(body.Active)
	}

	record, err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Users.UpdateServiceAccount(ctx, incoming)

	if err != nil {
		a.renderServiceAccountError(w, r, err, "UpdateServiceAccount", "Failed to update service account")

		return
	}

	render.JSON(w, r, ServiceAccountResponse(convertServiceAccount(record)))
}

// DeleteServiceAccount implements the v1.ServerInterface.
func (a *API) DeleteServiceAccount(w http.ResponseWriter, r *http.Request, _ ServiceAccountID) {
	ctx := r.Context()
	record := a.ServiceAccountFromContext(ctx)

	if err := a.storage.WithPrincipal(
		current.GetUser(ctx),
	).Users.DeleteServiceAccount(ctx, record.ID); err != nil {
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

func (a *API) renderServiceAccountError(w http.ResponseWriter, r *http.Request, err error, action, message string) {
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
			Message: ToPtr("Failed to validate service account"),
			Errors:  ToPtr(validations),
		})

		return
	}

	slog.Error(
		message,
		slog.Any("error", err),
		slog.String("action", action),
	)

	a.RenderNotify(w, r, Notification{
		Message: ToPtr(message),
		Status:  ToPtr(http.StatusInternalServerError),
	})
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}

	return FromPtr(value)
}

func convertServiceAccount(record *model.User) ServiceAccount {
	return ServiceAccount{
		ID:        record.ID,
		Username:  record.Username,
		Fullname:  ToPtr(record.Fullname),
		Active:    record.Active,
		CreatedAt: ToPtr(record.CreatedAt),
		UpdatedAt: ToPtr(record.UpdatedAt),
	}
}
