package v1

import (
	"context"

	"github.com/kleister/kleister-api/pkg/model"
)

// contextKey provides a type for use with context.WithValue.
type contextKey string

const (
	minecraftContext contextKey = "minecraft"
	forgeContext     contextKey = "forge"
	neoforgeContext  contextKey = "neoforge"
	quiltContext     contextKey = "quilt"
	fabricContext    contextKey = "fabric"
	packContext      contextKey = "pack"
	buildContext     contextKey = "build"
	modContext       contextKey = "mod"
	versionContext   contextKey = "version"
	groupContext     contextKey = "group"
	userContext      contextKey = "user"

	serviceAccountContext contextKey = "service_account"
)

// MinecraftFromContext is used to get the requested minecraft from the context.
func (a *API) MinecraftFromContext(ctx context.Context) *model.Minecraft {
	record, ok := ctx.Value(minecraftContext).(*model.Minecraft)

	if !ok {
		return nil
	}

	return record
}

// ForgeFromContext is used to get the requested forge from the context.
func (a *API) ForgeFromContext(ctx context.Context) *model.Forge {
	record, ok := ctx.Value(forgeContext).(*model.Forge)

	if !ok {
		return nil
	}

	return record
}

// NeoforgeFromContext is used to get the requested neoforge from the context.
func (a *API) NeoforgeFromContext(ctx context.Context) *model.Neoforge {
	record, ok := ctx.Value(neoforgeContext).(*model.Neoforge)

	if !ok {
		return nil
	}

	return record
}

// QuiltFromContext is used to get the requested quilt from the context.
func (a *API) QuiltFromContext(ctx context.Context) *model.Quilt {
	record, ok := ctx.Value(quiltContext).(*model.Quilt)

	if !ok {
		return nil
	}

	return record
}

// FabricFromContext is used to get the requested fabric from the context.
func (a *API) FabricFromContext(ctx context.Context) *model.Fabric {
	record, ok := ctx.Value(fabricContext).(*model.Fabric)

	if !ok {
		return nil
	}

	return record
}

// PackFromContext is used to get the requested pack from the context.
func (a *API) PackFromContext(ctx context.Context) *model.Pack {
	record, ok := ctx.Value(packContext).(*model.Pack)

	if !ok {
		return nil
	}

	return record
}

// BuildFromContext is used to get the requested build from the context.
func (a *API) BuildFromContext(ctx context.Context) *model.Build {
	record, ok := ctx.Value(buildContext).(*model.Build)

	if !ok {
		return nil
	}

	return record
}

// ModFromContext is used to get the requested mod from the context.
func (a *API) ModFromContext(ctx context.Context) *model.Mod {
	record, ok := ctx.Value(modContext).(*model.Mod)

	if !ok {
		return nil
	}

	return record
}

// VersionFromContext is used to get the requested version from the context.
func (a *API) VersionFromContext(ctx context.Context) *model.Version {
	record, ok := ctx.Value(versionContext).(*model.Version)

	if !ok {
		return nil
	}

	return record
}

// GroupFromContext is used to get the requested group from the context.
func (a *API) GroupFromContext(ctx context.Context) *model.Group {
	record, ok := ctx.Value(groupContext).(*model.Group)

	if !ok {
		return nil
	}

	return record
}

// UserFromContext is used to get the requested user from the context.
func (a *API) UserFromContext(ctx context.Context) *model.User {
	record, ok := ctx.Value(userContext).(*model.User)

	if !ok {
		return nil
	}

	return record
}

// ServiceAccountFromContext is used to get the requested service account from the context.
func (a *API) ServiceAccountFromContext(ctx context.Context) *model.User {
	record, ok := ctx.Value(serviceAccountContext).(*model.User)

	if !ok {
		return nil
	}

	return record
}
