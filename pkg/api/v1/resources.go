package v1

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/store"
)

// PlatformObject is the object of the rules that only platform admins pass.
const PlatformObject = "platform:kleister"

// ruleObjectTypes are the record types a rule may name and their relations,
// the types of the authorization model.
var ruleObjectTypes = map[string][]string{
	"pack":    {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"mod":     {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"build":   {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"version": {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"group":   {model.OwnerPerm, model.AdminPerm, model.UserPerm},
}

// mutatingReads are operations that change state although they are GETs.
var mutatingReads = map[string]bool{}

// recordID returns the id of the loaded record of the given type, or the one
// of the path when it is none.
func (a *API) recordID(ctx context.Context, kind, fallback string) string {
	switch kind {
	case "pack":
		if record := a.PackFromContext(ctx); record != nil {
			return record.ID
		}
	case "mod":
		if record := a.ModFromContext(ctx); record != nil {
			return record.ID
		}
	case "build":
		if record := a.BuildFromContext(ctx); record != nil {
			return record.ID
		}
	case "version":
		if record := a.VersionFromContext(ctx); record != nil {
			return record.ID
		}
	case "group":
		if record := a.GroupFromContext(ctx); record != nil {
			return record.ID
		}
	}

	return fallback
}

var errParentMissing = errors.New("parent record is missing")

// resources are the records a path may name, parents before their children.
var resources = []struct {
	param   string
	kind    string
	missing error
	load    func(ctx context.Context, a *API, id string) (context.Context, error)
}{
	{"minecraft_id", "minecraft", store.ErrMinecraftNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Minecraft.Show(ctx, id)

		return context.WithValue(ctx, minecraftContext, record), err
	}},
	{"forge_id", "forge", store.ErrForgeNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Forge.Show(ctx, id)

		return context.WithValue(ctx, forgeContext, record), err
	}},
	{"neoforge_id", "neoforge", store.ErrNeoforgeNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Neoforge.Show(ctx, id)

		return context.WithValue(ctx, neoforgeContext, record), err
	}},
	{"quilt_id", "quilt", store.ErrQuiltNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Quilt.Show(ctx, id)

		return context.WithValue(ctx, quiltContext, record), err
	}},
	{"fabric_id", "fabric", store.ErrFabricNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Fabric.Show(ctx, id)

		return context.WithValue(ctx, fabricContext, record), err
	}},
	{"pack_id", "pack", store.ErrPackNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Packs.Show(ctx, id)

		return context.WithValue(ctx, packContext, record), err
	}},
	{"build_id", "build", store.ErrBuildNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		pack := a.PackFromContext(ctx)

		if pack == nil {
			return ctx, errParentMissing
		}

		record, err := a.storage.Builds.Show(ctx, pack, id)

		return context.WithValue(ctx, buildContext, record), err
	}},
	{"mod_id", "mod", store.ErrModNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Mods.Show(ctx, id)

		return context.WithValue(ctx, modContext, record), err
	}},
	{"version_id", "version", store.ErrVersionNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		mod := a.ModFromContext(ctx)

		if mod == nil {
			return ctx, errParentMissing
		}

		record, err := a.storage.Versions.Show(ctx, mod, id)

		return context.WithValue(ctx, versionContext, record), err
	}},
	{"group_id", "group", store.ErrGroupNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Groups.Show(ctx, id)

		return context.WithValue(ctx, groupContext, record), err
	}},
	{"service_account_id", "service account", store.ErrServiceAccountNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Users.ShowServiceAccount(ctx, id)

		return context.WithValue(ctx, serviceAccountContext, record), err
	}},
	{"user_id", "user", store.ErrUserNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Users.Show(ctx, id)

		// User routes address people only, service accounts are reached
		// through their own routes and a user route answers 404 for them.
		if err == nil && record.Kind == model.UserKindService {
			return ctx, store.ErrUserNotFound
		}

		return context.WithValue(ctx, userContext, record), err
	}},
}

// Resources loads the records the path of an operation names, parent first,
// and puts them into the context for the handler. A record that is missing
// answers 404, a path parameter without a loader is not an error.
func (a *API) Resources(ctx context.Context, r *http.Request, op *Operation) (context.Context, int, string) {
	for _, param := range op.Params {
		for _, resource := range resources {
			if resource.param != param {
				continue
			}

			id := chi.URLParam(r, param)

			if id == "" {
				break
			}

			next, err := resource.load(ctx, a, id)

			if err != nil {
				if errors.Is(err, resource.missing) || errors.Is(err, errParentMissing) {
					return ctx, http.StatusNotFound, "Failed to find " + resource.kind
				}

				slog.Error(
					"Failed to load "+resource.kind,
					slog.Any("error", err),
					slog.String("operation", op.ID),
					slog.String("param", param),
				)

				return ctx, http.StatusInternalServerError, "Failed to load " + resource.kind
			}

			ctx = next

			break
		}
	}

	return ctx, 0, ""
}
