package v1

import (
	"context"
	"errors"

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

// lookupOf adapts the show of a store, which finds a record by id or slug, to
// a Lookup: the record found must carry the value as id or as slug, so a slug
// that looks like an id never answers for an id. A type without a slug
// (slugOf nil) is reachable by id only.
func lookupOf[T any](
	missing error,
	show func(ctx context.Context, value string) (*T, error),
	idOf func(*T) string,
	slugOf func(*T) string,
) Lookup {
	return recordLookup[T]{missing: missing, show: show, idOf: idOf, slugOf: slugOf}
}

type recordLookup[T any] struct {
	missing error
	show    func(ctx context.Context, value string) (*T, error)
	idOf    func(*T) string
	slugOf  func(*T) string
}

func (l recordLookup[T]) find(ctx context.Context, value string, of func(*T) string) (any, string, error) {
	if of == nil {
		return nil, "", l.missing
	}

	record, err := l.show(ctx, value)

	if err != nil {
		return nil, "", err
	}

	if of(record) != value {
		return nil, "", l.missing
	}

	return record, l.idOf(record), nil
}

func (l recordLookup[T]) ByID(ctx context.Context, id string) (any, string, error) {
	return l.find(ctx, id, l.idOf)
}

func (l recordLookup[T]) BySlug(ctx context.Context, slug string) (any, string, error) {
	return l.find(ctx, slug, l.slugOf)
}

// resources is the table of this repository: which path parameter names which
// record, under which object type the relations are asked and how the record
// is found, below its parents. The game versions are addressed by their name.
func (a *API) resources() []Resource {
	pack := func(ctx context.Context) (*model.Pack, error) {
		if record := a.PackFromContext(ctx); record != nil {
			return record, nil
		}

		return nil, store.ErrPackNotFound
	}

	mod := func(ctx context.Context) (*model.Mod, error) {
		if record := a.ModFromContext(ctx); record != nil {
			return record, nil
		}

		return nil, store.ErrModNotFound
	}

	// failing is the lookup of a record whose parent is missing.
	failing := func(missing error) Lookup {
		return lookupOf(missing, func(context.Context, string) (*model.Pack, error) {
			return nil, missing
		}, func(*model.Pack) string { return "" }, nil)
	}

	return []Resource{
		{
			Param: "minecraft_id", Name: "minecraft", Key: minecraftContext, Missing: store.ErrMinecraftNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrMinecraftNotFound, a.storage.Minecraft.Show,
					func(r *model.Minecraft) string { return r.ID }, func(r *model.Minecraft) string { return r.Name })
			},
		},
		{
			Param: "forge_id", Name: "forge", Key: forgeContext, Missing: store.ErrForgeNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrForgeNotFound, a.storage.Forge.Show,
					func(r *model.Forge) string { return r.ID }, func(r *model.Forge) string { return r.Name })
			},
		},
		{
			Param: "neoforge_id", Name: "neoforge", Key: neoforgeContext, Missing: store.ErrNeoforgeNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrNeoforgeNotFound, a.storage.Neoforge.Show,
					func(r *model.Neoforge) string { return r.ID }, func(r *model.Neoforge) string { return r.Name })
			},
		},
		{
			Param: "quilt_id", Name: "quilt", Key: quiltContext, Missing: store.ErrQuiltNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrQuiltNotFound, a.storage.Quilt.Show,
					func(r *model.Quilt) string { return r.ID }, func(r *model.Quilt) string { return r.Name })
			},
		},
		{
			Param: "fabric_id", Name: "fabric", Key: fabricContext, Missing: store.ErrFabricNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrFabricNotFound, a.storage.Fabric.Show,
					func(r *model.Fabric) string { return r.ID }, func(r *model.Fabric) string { return r.Name })
			},
		},
		{
			Param: "pack_id", Kind: "pack", Name: "pack", Key: packContext, Missing: store.ErrPackNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrPackNotFound, a.storage.Packs.Show,
					func(r *model.Pack) string { return r.ID }, func(r *model.Pack) string { return r.Slug })
			},
		},
		{
			Param: "build_id", Kind: "build", Name: "build", Key: buildContext, Missing: store.ErrBuildNotFound,
			Lookup: func(ctx context.Context) Lookup {
				parent, err := pack(ctx)

				if err != nil {
					return failing(store.ErrBuildNotFound)
				}

				return lookupOf(store.ErrBuildNotFound,
					func(ctx context.Context, v string) (*model.Build, error) {
						return a.storage.Builds.Show(ctx, parent, v)
					},
					func(r *model.Build) string { return r.ID }, func(r *model.Build) string { return r.Name })
			},
		},
		{
			Param: "mod_id", Kind: "mod", Name: "mod", Key: modContext, Missing: store.ErrModNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrModNotFound, a.storage.Mods.Show,
					func(r *model.Mod) string { return r.ID }, func(r *model.Mod) string { return r.Slug })
			},
		},
		{
			Param: "version_id", Kind: "version", Name: "version", Key: versionContext, Missing: store.ErrVersionNotFound,
			Lookup: func(ctx context.Context) Lookup {
				parent, err := mod(ctx)

				if err != nil {
					return failing(store.ErrVersionNotFound)
				}

				return lookupOf(store.ErrVersionNotFound,
					func(ctx context.Context, v string) (*model.Version, error) {
						return a.storage.Versions.Show(ctx, parent, v)
					},
					func(r *model.Version) string { return r.ID }, func(r *model.Version) string { return r.Name })
			},
		},
		{
			Param: "group_id", Kind: "group", Name: "group", Key: groupContext, Missing: store.ErrGroupNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrGroupNotFound, a.storage.Groups.Show,
					func(r *model.Group) string { return r.ID }, func(r *model.Group) string { return r.Slug })
			},
		},
		{
			Param: "service_account_id", Name: "service account", Key: serviceAccountContext, Missing: store.ErrServiceAccountNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrServiceAccountNotFound, a.storage.Users.ShowServiceAccount,
					func(r *model.User) string { return r.ID }, func(r *model.User) string { return r.Username })
			},
		},
		{
			Param: "user_id", Name: "user", Key: userContext, Missing: store.ErrUserNotFound,
			Lookup: func(context.Context) Lookup {
				return lookupOf(store.ErrUserNotFound,
					func(ctx context.Context, v string) (*model.User, error) {
						record, err := a.storage.Users.Show(ctx, v)

						// User routes address people only, service accounts are
						// reached through their own routes.
						if err == nil && record.Kind == model.UserKindService {
							return nil, store.ErrUserNotFound
						}

						return record, err
					},
					func(r *model.User) string { return r.ID }, func(r *model.User) string { return r.Username })
			},
		},
	}
}

// isNotFound reports whether the error is one of the not found errors of the
// parents of a record.
func isNotFound(err error) bool {
	return errors.Is(err, store.ErrPackNotFound) ||
		errors.Is(err, store.ErrModNotFound)
}
