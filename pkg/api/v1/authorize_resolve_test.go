package v1

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

var (
	errThingMissing  = errors.New("thing missing")
	errParentMissing = errors.New("parent missing")
)

const (
	idOne = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	idTwo = "01JABCDEFGHJKMNPQRSTVWXYZ1"
)

type thing struct{ ID, Slug string }

// fakeLookup knows two records, one of them has a slug that has the shape of
// an id.
type fakeLookup struct {
	records []thing
	missing error
}

func (f fakeLookup) ByID(_ context.Context, id string) (any, string, error) {
	for _, r := range f.records {
		if r.ID == id {
			return r, r.ID, nil
		}
	}

	return nil, "", f.missing
}

func (f fakeLookup) BySlug(_ context.Context, slug string) (any, string, error) {
	for _, r := range f.records {
		if r.Slug == slug {
			return r, r.ID, nil
		}
	}

	return nil, "", f.missing
}

type thingKey struct{}

func fakeResolver() *Resolver {
	return NewResolver([]Resource{
		{
			Param: "thing_id", Kind: "thing", Name: "thing", Key: thingKey{}, Missing: errThingMissing,
			Lookup: func(ctx context.Context) Lookup {
				// A thing belongs to a parent that an earlier parameter loads.
				if ctx.Value(recordIDKey("parent")) == nil {
					return fakeLookup{missing: errThingMissing}
				}

				return fakeLookup{missing: errThingMissing, records: []thing{
					{ID: idOne, Slug: "first"},
					{ID: idTwo, Slug: idOne[:25] + "9"},
					{ID: "01JABCDEFGHJKMNPQRSTVWXYZ2", Slug: idTwo},
				}}
			},
		},
		{
			Param: "parent_id", Kind: "parent", Name: "parent", Key: "parent", Missing: errParentMissing,
			Lookup: func(context.Context) Lookup {
				return fakeLookup{missing: errParentMissing, records: []thing{{ID: "01PARENT", Slug: "parent-one"}}}
			},
		},
	}, func(err error) bool { return errors.Is(err, errParentMissing) })
}

func resolve(t *testing.T, resolver *Resolver, path string, params ...string) (context.Context, int) {
	t.Helper()

	var (
		ctx    context.Context
		status int
	)

	router := chi.NewRouter()
	router.Get("/parents/{parent_id}/things/{thing_id}", func(w http.ResponseWriter, r *http.Request) {
		ctx, status, _ = resolver.Load(r.Context(), r, &Operation{ID: "Get", Params: params})
	})

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))

	return ctx, status
}

func TestResolverFindsARecordByIDOrSlug(t *testing.T) {
	order := []string{"parent_id", "thing_id"}

	for name, tc := range map[string]struct {
		value  string
		status int
		id     string
	}{
		"id":                               {idOne, 0, idOne},
		"slug":                             {"first", 0, idOne},
		"slug that looks like an id":       {idOne[:25] + "9", 0, idTwo},
		"id wins over the slug of another": {idTwo, 0, idTwo},
		"unknown":                          {"nope", http.StatusNotFound, ""},
		"unknown id":                       {"01JZZZZZZZZZZZZZZZZZZZZZZZ", http.StatusNotFound, ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, status := resolve(t, fakeResolver(), "/parents/parent-one/things/"+tc.value, order...)

			require.Equal(t, tc.status, status)

			if tc.status == 0 {
				require.Equal(t, tc.id, fakeResolver().Identify(ctx, "thing", tc.value), "relations are asked for the id")
				require.NotNil(t, ctx.Value(thingKey{}))
			}
		})
	}
}

func TestResolverRefusesARecordWithoutItsParent(t *testing.T) {
	// The parent of the path does not exist, the child is not looked at.
	_, status := resolve(t, fakeResolver(), "/parents/ghost/things/first", "parent_id", "thing_id")
	require.Equal(t, http.StatusNotFound, status)

	// A child whose parent is not loaded is not found either.
	_, status = resolve(t, fakeResolver(), "/parents/parent-one/things/first", "thing_id")
	require.Equal(t, http.StatusNotFound, status)
}

func TestIdentifyFallsBackToThePathWhenNothingIsLoaded(t *testing.T) {
	require.Equal(t, "whatever", fakeResolver().Identify(context.Background(), "thing", "whatever"))
}

func TestAnIDOnlyTypeDoesNotAnswerForASlug(t *testing.T) {
	lookup := lookupOf(errThingMissing,
		func(context.Context, string) (*thing, error) { return &thing{ID: idOne, Slug: "first"}, nil },
		func(r *thing) string { return r.ID }, nil)

	_, _, err := lookup.BySlug(context.Background(), "first")
	require.ErrorIs(t, err, errThingMissing)

	_, id, err := lookup.ByID(context.Background(), idOne)
	require.NoError(t, err)
	require.Equal(t, idOne, id)

	// The show of a store matches id or slug, a record that is found by the
	// other one does not answer.
	_, _, err = lookup.ByID(context.Background(), "first")
	require.ErrorIs(t, err, errThingMissing)
}

// A slug in the path is resolved first and the relation is asked for the id of
// the record, a denial answers 404.
func TestRelationsAreAskedForTheIDOfASlugAndDenialIsNotFound(t *testing.T) {
	for name, allowed := range map[string]bool{"allowed": true, "denied": false} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			checker := authz.NewMockChecker(ctrl)

			checker.EXPECT().
				Check(gomock.Any(), "user:member", "user", "project:01PARENT").
				Return(allowed, nil).
				Times(1)

			resolver := fakeResolver()

			// The project route of the test contract, the fake resolver knows
			// the parameter under its own name, so the object is the parent.
			operations := Operations{"GET /parents/{project_id}": {
				ID: "Parent", Method: http.MethodGet, Path: "/parents/{project_id}", Params: []string{"project_id"},
				Rule: Rule{Relation: "user", Object: "project:{project_id}"},
			}}
			authorizer := NewAuthorizer(operations, checker, NewResolver([]Resource{{
				Param: "project_id", Kind: "project", Name: "parent", Key: "parent", Missing: errParentMissing,
				Lookup: func(context.Context) Lookup {
					return fakeLookup{missing: errParentMissing, records: []thing{{ID: "01PARENT", Slug: "parent-one"}}}
				},
			}}, nil).Load, resolver.Identify, "/api/v1", nil)

			res := serveAs(t, authorizer, &model.User{ID: "member"}, "/api/v1/parents/{project_id}", "/api/v1/parents/parent-one")

			if allowed {
				require.Equal(t, http.StatusOK, res.Code)
			} else {
				require.Equal(t, http.StatusNotFound, res.Code)
			}
		})
	}
}
