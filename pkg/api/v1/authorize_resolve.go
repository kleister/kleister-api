package v1

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"
)

// Lookup finds the record of one resource type. A path names a record by its
// id or by its slug, and the resolver decides which of the two a value is.
type Lookup interface {
	// ByID returns the record with the id and the id of the record.
	ByID(ctx context.Context, id string) (any, string, error)

	// BySlug returns the record with the slug and the id of the record.
	BySlug(ctx context.Context, slug string) (any, string, error)
}

// Resource describes one path parameter: the type of the record it names, where
// the loaded record goes in the context and how it is found. A parent of the
// record is in the context when the lookup is built, parents come first in the
// path.
type Resource struct {
	// Param is the name of the path parameter.
	Param string

	// Kind is the object type of the relations that are asked for the record,
	// empty when no relation names this type.
	Kind string

	// Name is the name of the record in messages.
	Name string

	// Key is the key the loaded record is put into the context under.
	Key any

	// Missing is the error of the lookup that says the record does not exist.
	Missing error

	// Lookup builds the lookup for a request, nil when the record is only
	// reachable with the records of its path missing.
	Lookup func(ctx context.Context) Lookup
}

type recordIDKey string

// Resolver loads the records of the path of an operation and tells the id of
// a loaded record to the relation checks.
type Resolver struct {
	resources map[string]Resource
	notFound  func(error) bool
}

// NewResolver builds the resolver of a table of resources. NotFound tells
// whether an error is one of the not found errors of the parents of a record,
// it may be nil.
func NewResolver(resources []Resource, notFound func(error) bool) *Resolver {
	table := make(map[string]Resource, len(resources))

	for _, resource := range resources {
		table[resource.Param] = resource
	}

	return &Resolver{resources: table, notFound: notFound}
}

// isID tells whether a path value has the shape of an id.
func isID(value string) bool {
	_, err := ulid.ParseStrict(value)

	return err == nil
}

// find resolves a value as an id when it has the shape of one and as a slug
// otherwise. A value of the shape of an id that no record has is tried as a
// slug too, so a slug may look like an id and only the real id wins.
func find(ctx context.Context, lookup Lookup, value string) (any, string, error) {
	if isID(value) {
		record, id, err := lookup.ByID(ctx, value)

		if err == nil {
			return record, id, nil
		}

		slugged, sluggedID, serr := lookup.BySlug(ctx, value)

		if serr != nil {
			// The lookup by id told the first and better reason.
			return nil, "", err
		}

		return slugged, sluggedID, nil
	}

	return lookup.BySlug(ctx, value)
}

// Load is the Loader of the authorizer: it loads the records the path names,
// parents first, into the context. A record that is missing answers 404, a
// path parameter that is no resource is left alone.
func (r *Resolver) Load(ctx context.Context, req *http.Request, op *Operation) (context.Context, int, string) {
	for _, param := range op.Params {
		resource, ok := r.resources[param]

		if !ok {
			continue
		}

		var (
			record any
			id     string
			err    error
		)

		if resource.Lookup == nil {
			err = resource.Missing
		} else {
			record, id, err = find(ctx, resource.Lookup(ctx), chi.URLParam(req, param))
		}

		if err != nil {
			if resource.Missing != nil && errors.Is(err, resource.Missing) {
				return ctx, http.StatusNotFound, "Failed to find " + resource.Name
			}

			if r.notFound != nil && r.notFound(err) {
				return ctx, http.StatusNotFound, "Failed to find the resource"
			}

			slog.Error(
				"Failed to load "+resource.Name,
				slog.Any("error", err),
				slog.String("operation", op.ID),
				slog.String("param", param),
			)

			return ctx, http.StatusInternalServerError, "Failed to load " + resource.Name
		}

		ctx = context.WithValue(ctx, resource.Key, record)

		if resource.Kind != "" {
			ctx = context.WithValue(ctx, recordIDKey(resource.Kind), id)
		}
	}

	return ctx, 0, ""
}

// Identify is the Identify of the authorizer: the id of the loaded record of
// the type, relations are always asked for the id and never for a slug. The
// fallback is the value of the path.
func (r *Resolver) Identify(ctx context.Context, kind, fallback string) string {
	if id, ok := ctx.Value(recordIDKey(kind)).(string); ok && id != "" {
		return id
	}

	return fallback
}
