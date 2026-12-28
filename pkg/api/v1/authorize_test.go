package v1

import (
	"context"
	"errors"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/kleister/kleister-api/pkg/upload"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestEveryOperationDeclaresItsAuthorization(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	operations := 0

	for _, item := range spec.Paths.Map() {
		operations += len(item.Operations())
	}

	routes, err := RoutesOf(spec)
	require.NoError(t, err)
	require.Len(t, routes, operations)

	for _, route := range routes {
		require.NotEmpty(t, route.OperationID)
		require.NotEmpty(t, route.Rule.Kind(), route.OperationID)
	}
}

func TestOperationWithoutRuleFails(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	for _, item := range spec.Paths.Map() {
		for _, operation := range item.Operations() {
			delete(operation.Extensions, "x-authz")

			_, err := RoutesOf(spec)
			require.ErrorContains(t, err, operation.OperationID)

			return
		}
	}
}

func TestMalformedRulesFail(t *testing.T) {
	cases := map[string]map[string]any{
		"unknown key":        {"public": true, "who": "me"},
		"public with more":   {"public": true, "authenticated": true},
		"relation unknown":   {"relation": "boss", "object": "pack:{pack_id}"},
		"object unknown":     {"relation": "admin", "object": "spaceship:{pack_id}"},
		"platform relation":  {"relation": "user", "object": "platform:kleister"},
		"list unauthorised":  {"list": "pack"},
		"missing object":     {"relation": "admin"},
		"also is incomplete": {"relation": "admin", "object": "pack:{pack_id}", "also": []any{map[string]any{"relation": "admin"}}},
	}

	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseRule("Op", raw)
			require.Error(t, err)
		})
	}

	rule, err := parseRule("Op", map[string]any{
		"relation": "admin",
		"object":   "pack:{pack_id}",
		"also":     []any{map[string]any{"relation": "user", "object": "mod:{mod_id}"}},
	})
	require.NoError(t, err)
	require.Len(t, rule.Also, 1)
}

func TestRulePathParametersExistInPath(t *testing.T) {
	spec := &openapi3.T{Paths: openapi3.NewPaths()}
	spec.Paths.Set("/things", &openapi3.PathItem{
		Get: &openapi3.Operation{
			OperationID: "ListThings",
			Extensions:  map[string]any{"x-authz": map[string]any{"relation": "admin", "object": "pack:{pack_id}"}},
		},
	})

	_, err := RoutesOf(spec)
	require.ErrorContains(t, err, "pack_id")
}

// authzFixture is the contract served with the authorization middleware, a
// real store for the records of the path and a mock of the backend.
type authzFixture struct {
	handler http.Handler
	checker *authz.MockChecker
	broker  *queue.MockBroker
	api     *API
}

func newAuthzFixture(t *testing.T, root string) *authzFixture {
	t.Helper()

	dir := t.TempDir()
	ctrl := gomock.NewController(t)
	checker := authz.NewMockChecker(ctrl)
	broker := queue.NewMockBroker(ctrl)

	uploads, err := upload.NewFileUpload(config.Upload{Path: filepath.Join(dir, "uploads"), Perms: "0755"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = uploads.Close() })

	storage, err := store.NewStore(
		config.Database{
			Driver:  "sqlite3",
			Name:    filepath.Join(dir, "kleister.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
		},
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		uploads,
		checker,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = storage.Close() })

	_, err = storage.Migrate(context.Background())
	require.NoError(t, err)

	_, err = storage.Handle().NewInsert().Model(&model.Pack{ID: "pack1", Slug: "alpha", Name: "Alpha"}).Exec(context.Background())
	require.NoError(t, err)

	_, err = storage.Handle().NewInsert().Model(&model.Build{ID: "build1", PackID: "pack1", Name: "One"}).Exec(context.Background())
	require.NoError(t, err)

	api := New(&config.Config{Server: config.Server{Root: root}}, nil, nil, uploads, storage, broker)

	users := map[string]*model.User{
		"admin": {ID: "u1", Username: "admin", Admin: true},
		"user":  {ID: "u2", Username: "user"},
	}

	mux := chi.NewRouter()
	mux.Use(current.Middleware)
	mux.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if user, ok := users[r.Header.Get("X-User")]; ok {
				current.SetUser(r.Context(), user)
			}

			next.ServeHTTP(w, r)
		})
	})

	mux.Route(root, func(r chi.Router) {
		r.Route("/api/v1", func(r chi.Router) {
			HandlerWithOptions(Unimplemented{}, ChiServerOptions{
				BaseRouter:  r,
				Middlewares: []MiddlewareFunc{api.Authorize},
			})
		})
	})

	return &authzFixture{handler: mux, checker: checker, broker: broker, api: api}
}

func TestAuthorizeAnswers(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		user   string
		status int
		// check is what the backend is asked and answers, nil when it must
		// not be asked at all.
		check *struct {
			relation, object string
			allow            bool
			err              error
		}
	}{
		{name: "public without user", method: http.MethodGet, path: "/auth/providers", status: http.StatusNotImplemented},
		{name: "authenticated without user", method: http.MethodGet, path: "/profile/self", status: http.StatusForbidden},
		{name: "authenticated with user", method: http.MethodGet, path: "/profile/self", user: "user", status: http.StatusNotImplemented},
		{name: "list is the handlers business", method: http.MethodGet, path: "/packs", user: "user", status: http.StatusNotImplemented},
		{name: "listing is open to a user", method: http.MethodGet, path: "/groups", user: "user", status: http.StatusNotImplemented},
		{name: "platform rule denies a user on write", method: http.MethodPost, path: "/groups", user: "user", status: http.StatusForbidden},
		{name: "platform rule allows an admin", method: http.MethodPost, path: "/groups", user: "admin", status: http.StatusNotImplemented},
		{name: "platform rule on a path", method: http.MethodGet, path: "/users/nobody", user: "user", status: http.StatusForbidden},
		{name: "admin skips the backend", method: http.MethodDelete, path: "/packs/pack1", user: "admin", status: http.StatusNotImplemented},
		{name: "missing record answers 404", method: http.MethodGet, path: "/packs/nothing", user: "user", status: http.StatusNotFound},
		{name: "missing record of the admin answers 404", method: http.MethodGet, path: "/packs/nothing", user: "admin", status: http.StatusNotFound},
		{name: "missing build answers 404", method: http.MethodGet, path: "/packs/pack1/builds/nothing", user: "user", status: http.StatusNotFound},
		{
			name: "allowed by the backend", method: http.MethodGet, path: "/packs/pack1", user: "user", status: http.StatusNotImplemented,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"user", "pack:pack1", true, nil},
		},
		{
			name: "slug is looked up as id", method: http.MethodPut, path: "/packs/alpha", user: "user", status: http.StatusNotFound,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"admin", "pack:pack1", false, nil},
		},
		{
			name: "build is checked on the build", method: http.MethodPut, path: "/packs/pack1/builds/build1", user: "user", status: http.StatusNotImplemented,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"admin", "build:build1", true, nil},
		},
		{
			name: "backend down never lets through", method: http.MethodGet, path: "/packs/pack1", user: "user", status: http.StatusServiceUnavailable,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"user", "pack:pack1", false, errors.New("backend is down")},
		},
	}

	for _, root := range []string{"/", "/kleister"} {
		for _, tc := range cases {
			t.Run(root+" "+tc.name, func(t *testing.T) {
				fixture := newAuthzFixture(t, root)

				if tc.check != nil {
					fixture.checker.EXPECT().
						Check(gomock.Any(), "user:u2", tc.check.relation, tc.check.object).
						Return(tc.check.allow, tc.check.err).
						Times(1)
				}

				base := root
				if base == "/" {
					base = ""
				}

				req := httptest.NewRequest(tc.method, base+"/api/v1"+tc.path, nil)

				if tc.user != "" {
					req.Header.Set("X-User", tc.user)
				}

				rec := httptest.NewRecorder()
				fixture.handler.ServeHTTP(rec, req)

				// Unimplemented answers 501, that is what an allowed request gets.
				require.Equal(t, tc.status, rec.Code)
			})
		}
	}
}

func TestAuthorizeLoadsRecordsForTheHandler(t *testing.T) {
	fixture := newAuthzFixture(t, "/")

	var seen *model.Build

	mux := chi.NewRouter()
	mux.Use(current.Middleware)
	mux.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			current.SetUser(r.Context(), &model.User{ID: "u1", Admin: true})
			next.ServeHTTP(w, r)
		})
	})

	HandlerWithOptions(recordServer{seen: func(ctx context.Context) {
		seen = fixture.api.BuildFromContext(ctx)
		require.NotNil(t, fixture.api.PackFromContext(ctx))
	}}, ChiServerOptions{BaseRouter: mux, BaseURL: "/api/v1", Middlewares: []MiddlewareFunc{fixture.api.Authorize}})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/packs/pack1/builds/build1", nil))

	require.Equal(t, http.StatusNoContent, rec.Code)
	require.NotNil(t, seen)
	require.Equal(t, "build1", seen.ID)
}

type recordServer struct {
	Unimplemented

	seen func(ctx context.Context)
}

func (s recordServer) ShowBuild(w http.ResponseWriter, r *http.Request, _ PackID, _ BuildID) {
	s.seen(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func TestSessionRuleIsParsed(t *testing.T) {
	rule, err := parseRule("Op", map[string]any{"authenticated": true, "session": true})
	require.NoError(t, err)
	require.True(t, rule.Session)

	_, err = parseRule("Op", map[string]any{"public": true, "session": true})
	require.Error(t, err)
}

func TestCredentialOperationsAreSessionOnly(t *testing.T) {
	routes, err := Routes()
	require.NoError(t, err)

	session := []string{}

	for _, route := range routes {
		if route.Rule.Session {
			session = append(session, route.OperationID)
		}
	}

	require.ElementsMatch(t, []string{
		"RefreshAuth",
		"ListProfileTokens", "CreateProfileToken", "DeleteProfileToken",
		"ListServiceAccountTokens", "CreateServiceAccountToken", "DeleteServiceAccountToken",
		"ListServiceAccounts", "CreateServiceAccount", "UpdateServiceAccount", "DeleteServiceAccount",
	}, session)
}

func TestDeniedRelationLooksLikeAMissingRecord(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	fixture.checker.EXPECT().Check(gomock.Any(), "user:u2", "user", "pack:pack1").Return(false, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/packs/pack1", nil)
	req.Header.Set("X-User", "user")

	rec := httptest.NewRecorder()
	fixture.handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "Failed to find pack")
}

// every check of a rule, the ones of also included, must decide, and an
// undecidable one is a 503 that is counted and never a pass.
func TestAlsoChecksAreAllEnforced(t *testing.T) {
	rule := Rule{
		Relation: "user", Object: "pack:{pack_id}",
		Also: []Check{{Relation: "user", Object: "pack:{pack_id}"}},
	}

	for name, tc := range map[string]struct {
		first, second bool
		err           error
		status        int
	}{
		"both hold":          {true, true, nil, http.StatusNotImplemented},
		"second denies":      {true, false, nil, http.StatusNotFound},
		"second undecidable": {true, false, errors.New("down"), http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newAuthzFixture(t, "/")
			fixture.api.authorizer.routes["GET /packs/{pack_id}"] = Route{
				Method: "GET", Path: "/packs/{pack_id}", OperationID: "ShowPack", Rule: rule,
			}

			gomock.InOrder(
				fixture.checker.EXPECT().Check(gomock.Any(), "user:u2", "user", "pack:pack1").Return(tc.first, nil),
				fixture.checker.EXPECT().Check(gomock.Any(), "user:u2", "user", "pack:pack1").Return(tc.second, tc.err),
			)

			req := httptest.NewRequest(http.MethodGet, "/api/v1/packs/pack1", nil)
			req.Header.Set("X-User", "user")

			rec := httptest.NewRecorder()
			fixture.handler.ServeHTTP(rec, req)

			require.Equal(t, tc.status, rec.Code)
		})
	}
}

func TestCheckErrorsAreCountedWithTheNamespace(t *testing.T) {
	registry := metrics.New(metrics.WithNamespace("kleister_api"))
	counter := newCheckErrors(registry)

	api := &API{checkErrors: counter}
	api.countCheckError("user")

	require.Equal(t, 1.0, testutil.ToFloat64(counter.WithLabelValues("user")))

	families, err := registry.Registry.Gather()
	require.NoError(t, err)

	names := []string{}
	for _, f := range families {
		names = append(names, f.GetName())
	}

	require.Contains(t, names, "kleister_api_authz_check_errors_total")
}
