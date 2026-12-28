package v1

import (
	"context"
	"errors"
	"fmt"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"net/http"
	"net/http/httptest"
	"path"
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

// loadRule runs a raw x-authz value through the loader of the contract.
func loadRule(raw any) (Rule, error) {
	spec := &openapi3.T{Paths: openapi3.NewPaths()}
	spec.Paths.Set("/things/{pack_id}/{mod_id}", &openapi3.PathItem{
		Get: &openapi3.Operation{
			OperationID: "ListThings",
			Extensions:  map[string]any{"x-authz": raw},
		},
	})

	operations, err := LoadOperations(spec)

	if err != nil {
		return Rule{}, err
	}

	op, _ := operations.Lookup(http.MethodGet, "/things/{pack_id}/{mod_id}")

	return op.Rule, nil
}

// authorizerOf builds the middleware of the contract for the fixture.
func authorizerOf(t *testing.T, api *API, base string) MiddlewareFunc {
	t.Helper()

	spec, err := GetSpec()
	require.NoError(t, err)

	operations, err := LoadOperations(spec)
	require.NoError(t, err)

	return api.Authorizer(operations, base).Middleware
}

func TestEveryOperationDeclaresItsAuthorization(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	operations := 0

	for _, item := range spec.Paths.Map() {
		operations += len(item.Operations())
	}

	routes, err := LoadOperations(spec)
	require.NoError(t, err)
	require.Len(t, routes, operations)

	for _, route := range routes {
		require.NotEmpty(t, route.ID)
		require.NotEmpty(t, route.Rule.Kind(), route.ID)
	}
}

func TestOperationWithoutRuleFails(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	for _, item := range spec.Paths.Map() {
		for _, operation := range item.Operations() {
			delete(operation.Extensions, "x-authz")

			_, err := LoadOperations(spec)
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
			_, err := loadRule(raw)
			require.Error(t, err)
		})
	}

	rule, err := loadRule(map[string]any{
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

	_, err := LoadOperations(spec)
	require.ErrorContains(t, err, "pack_id")
}

// authzFixture is the contract served with the authorization middleware, a
// real store for the records of the path and a mock of the backend.
type authzFixture struct {
	handler http.Handler
	checker *authz.MockChecker
	broker  *queue.MockBroker
	api     *API

	// operations is the table the middleware of the fixture enforces, a test
	// may change the rule of an operation.
	operations Operations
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

	_, err = storage.Handle().NewInsert().Model(&model.Pack{ID: "01JPACK0000000000000000001", Slug: "alpha", Name: "Alpha"}).Exec(context.Background())
	require.NoError(t, err)

	_, err = storage.Handle().NewInsert().Model(&model.Build{ID: "01JBXXD0000000000000000001", PackID: "01JPACK0000000000000000001", Name: "One"}).Exec(context.Background())
	require.NoError(t, err)

	api := New(&config.Config{Server: config.Server{Root: root}}, nil, nil, nil, uploads, storage, broker)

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

	spec, err := GetSpec()
	require.NoError(t, err)

	operations, err := LoadOperations(spec)
	require.NoError(t, err)

	authorizer := api.Authorizer(operations, path.Join(root, "api", "v1"))

	mux.Route(root, func(r chi.Router) {
		r.Route("/api/v1", func(r chi.Router) {
			HandlerWithOptions(Unimplemented{}, ChiServerOptions{
				BaseRouter:  r,
				Middlewares: []MiddlewareFunc{authorizer.Middleware},
			})
		})
	})

	return &authzFixture{handler: mux, checker: checker, broker: broker, api: api, operations: operations}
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
		{name: "public without user", method: http.MethodGet, path: "/auth/config", status: http.StatusNotImplemented},
		{name: "authenticated without user", method: http.MethodGet, path: "/profile/self", status: http.StatusUnauthorized},
		{name: "authenticated with user", method: http.MethodGet, path: "/profile/self", user: "user", status: http.StatusNotImplemented},
		{name: "list is the handlers business", method: http.MethodGet, path: "/packs", user: "user", status: http.StatusNotImplemented},
		{name: "listing is open to a user", method: http.MethodGet, path: "/groups", user: "user", status: http.StatusNotImplemented},
		{name: "platform rule denies a user on write", method: http.MethodPost, path: "/groups", user: "user", status: http.StatusForbidden},
		{name: "platform rule allows an admin", method: http.MethodPost, path: "/groups", user: "admin", status: http.StatusNotImplemented},
		{name: "platform rule on a path", method: http.MethodGet, path: "/users/nobody", user: "user", status: http.StatusForbidden},
		{name: "admin skips the backend", method: http.MethodDelete, path: "/packs/01JPACK0000000000000000001", user: "admin", status: http.StatusNotImplemented},
		{name: "missing record answers 404", method: http.MethodGet, path: "/packs/nothing", user: "user", status: http.StatusNotFound},
		{name: "missing record of the admin answers 404", method: http.MethodGet, path: "/packs/nothing", user: "admin", status: http.StatusNotFound},
		{name: "missing build answers 404", method: http.MethodGet, path: "/packs/01JPACK0000000000000000001/builds/nothing", user: "user", status: http.StatusNotFound},
		{
			name: "a slug is asked for the id", method: http.MethodGet, path: "/packs/alpha", user: "user", status: http.StatusNotImplemented,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"user", "pack:01JPACK0000000000000000001", true, nil},
		},
		{
			name: "allowed by the backend", method: http.MethodGet, path: "/packs/01JPACK0000000000000000001", user: "user", status: http.StatusNotImplemented,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"user", "pack:01JPACK0000000000000000001", true, nil},
		},
		{
			name: "slug is looked up as id", method: http.MethodPut, path: "/packs/alpha", user: "user", status: http.StatusNotFound,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"admin", "pack:01JPACK0000000000000000001", false, nil},
		},
		{
			name: "build is checked on the build", method: http.MethodPut, path: "/packs/01JPACK0000000000000000001/builds/01JBXXD0000000000000000001", user: "user", status: http.StatusNotImplemented,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"admin", "build:01JBXXD0000000000000000001", true, nil},
		},
		{
			name: "backend down never lets through", method: http.MethodGet, path: "/packs/01JPACK0000000000000000001", user: "user", status: http.StatusServiceUnavailable,
			check: &struct {
				relation, object string
				allow            bool
				err              error
			}{"user", "pack:01JPACK0000000000000000001", false, errors.New("backend is down")},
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
	}}, ChiServerOptions{BaseRouter: mux, BaseURL: "/api/v1", Middlewares: []MiddlewareFunc{authorizerOf(t, fixture.api, "/api/v1")}})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/packs/01JPACK0000000000000000001/builds/01JBXXD0000000000000000001", nil))

	require.Equal(t, http.StatusNoContent, rec.Code)
	require.NotNil(t, seen)
	require.Equal(t, "01JBXXD0000000000000000001", seen.ID)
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
	rule, err := loadRule(map[string]any{"authenticated": true, "session": true})
	require.NoError(t, err)
	require.True(t, rule.Session)

	_, err = loadRule(map[string]any{"public": true, "session": true})
	require.Error(t, err)
}

func TestCredentialOperationsAreSessionOnly(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	routes, err := LoadOperations(spec)
	require.NoError(t, err)

	session := []string{}

	for _, route := range routes {
		if route.Rule.Session {
			session = append(session, route.ID)
		}
	}

	require.ElementsMatch(t, []string{
		"ListProfileTokens", "CreateProfileToken", "DeleteProfileToken",
		"ListServiceAccountTokens", "CreateServiceAccountToken", "DeleteServiceAccountToken",
		"ListServiceAccounts", "CreateServiceAccount", "UpdateServiceAccount", "DeleteServiceAccount",
	}, session)
}

func TestDeniedRelationLooksLikeAMissingRecord(t *testing.T) {
	fixture := newAuthzFixture(t, "/")
	fixture.checker.EXPECT().Check(gomock.Any(), "user:u2", "user", "pack:01JPACK0000000000000000001").Return(false, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/packs/01JPACK0000000000000000001", nil)
	req.Header.Set("X-User", "user")

	rec := httptest.NewRecorder()
	fixture.handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "Failed to find the resource")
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
			fixture.operations["GET /packs/{pack_id}"].Rule = rule

			gomock.InOrder(
				fixture.checker.EXPECT().Check(gomock.Any(), "user:u2", "user", "pack:01JPACK0000000000000000001").Return(tc.first, nil),
				fixture.checker.EXPECT().Check(gomock.Any(), "user:u2", "user", "pack:01JPACK0000000000000000001").Return(tc.second, tc.err),
			)

			req := httptest.NewRequest(http.MethodGet, "/api/v1/packs/01JPACK0000000000000000001", nil)
			req.Header.Set("X-User", "user")

			rec := httptest.NewRecorder()
			fixture.handler.ServeHTTP(rec, req)

			require.Equal(t, tc.status, rec.Code)
		})
	}
}

func TestCheckErrorsAreCountedWithTheNamespace(t *testing.T) {
	registry := metrics.New(metrics.WithNamespace("kleister_api"))
	counter := authzFailures(registry)

	counter.WithLabelValues("user").Inc()

	require.Equal(t, 1.0, testutil.ToFloat64(counter.WithLabelValues("user")))

	families, err := registry.Registry.Gather()
	require.NoError(t, err)

	names := []string{}
	for _, f := range families {
		names = append(names, f.GetName())
	}

	require.Contains(t, names, "kleister_api_authz_check_errors_total")
}

func TestListingAnswersUnavailableWhenTheBackendFails(t *testing.T) {
	failures := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "failures"}, []string{"relation"})
	api := &API{failures: failures}

	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/packs", nil)

	require.False(t, api.undecidable(res, req, errors.New("database is gone")))
	require.Equal(t, float64(0), testutil.ToFloat64(failures.WithLabelValues("list")))

	err := fmt.Errorf("%w: %w", authz.ErrUndecidable, errors.New("down"))

	require.True(t, api.undecidable(res, req, err))
	require.Equal(t, http.StatusServiceUnavailable, res.Code)
	require.Equal(t, float64(1), testutil.ToFloat64(failures.WithLabelValues("list")))
}

// Every problem of the contract is listed at once, not only the first.
func TestAllProblemsOfTheContractAreListed(t *testing.T) {
	spec, err := GetSpec()
	require.NoError(t, err)

	names := []string{}

	for _, item := range spec.Paths.Map() {
		for _, operation := range item.Operations() {
			if len(names) == 2 {
				break
			}

			delete(operation.Extensions, "x-authz")
			names = append(names, operation.OperationID)
		}
	}

	_, err = LoadOperations(spec)
	require.Len(t, names, 2)

	for _, name := range names {
		require.ErrorContains(t, err, name)
	}
}

// serveAs serves one request through the authorizer as the user.
func serveAs(t *testing.T, authorizer *Authorizer, user *model.User, pattern, target string) *httptest.ResponseRecorder {
	t.Helper()

	router := chi.NewRouter()
	router.Use(current.Middleware)
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			current.SetUser(r.Context(), user)
			next.ServeHTTP(w, r)
		})
	})
	router.Get(pattern, authorizer.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP)

	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, target, nil))

	return res
}
