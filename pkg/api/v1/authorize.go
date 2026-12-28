package v1

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/prometheus/client_golang/prometheus"
)

// Every operation of the OpenAPI contract declares what it needs in `x-authz`,
// and nothing else decides about a request:
//
//	x-authz: {relation: admin, object: "pack:{pack_id}"}   a relation to a record of the path
//	x-authz: {relation: admin, object: "platform:kleister"} platform admins
//	x-authz: {authenticated: true}                          any signed in user
//	x-authz: {authenticated: true, list: pack}              a list the handler scopes
//	x-authz: {public: true}                                 anyone, without credentials
//	x-authz: {relation: .., object: .., also: [{relation: .., object: ..}]}
//	                                                        more relations that all must hold
//	x-authz: {..., session: true}                           sessions only, access tokens get 403
//
// {name} is a path parameter of the operation. The records of the path
// (`{minecraft_id}`, `{pack_id}`, ...) are loaded into the request context for
// the handler, a missing one answers 404, and so does a relation the user
// lacks (platform rules answer 403). Anything that cannot be decided (no
// rule, unknown route, missing user, backend down) never lets a request
// through. A test fails for an operation without a rule.

const (
	// platformType is the object type of the rules for platform admins, the
	// admin flag of the signed in user answers them.
	platformType = "platform"

	// platformName is the one object of the platform type.
	platformName = "kleister"
)

// Rule is the parsed x-authz of an operation.
type Rule struct {
	// Public is an operation anyone may call without credentials.
	Public bool

	// Authenticated is an operation every signed in user may call.
	Authenticated bool

	// List names the type of records a list operation returns, the handler
	// scopes the result to what the user may see.
	List string

	// Relation and Object are what the signed in user needs, Object is
	// "<type>:{path_param}" or "platform:kleister".
	Relation string
	Object   string

	// Also are further relations that must hold after the first one.
	Also []Check

	// Session operations are for interactive sessions only, an access token
	// is refused there with 403. They are the ones that hand out or manage
	// credentials.
	Session bool
}

// Check is a single relation to an object.
type Check struct {
	Relation string
	Object   string
}

// Platform tells whether the rule asks for a platform admin.
func (r Rule) Platform() bool {
	return strings.HasPrefix(r.Object, platformType+":")
}

// Kind describes the rule for humans and the route listing.
func (r Rule) Kind() string {
	switch {
	case r.Public:
		return "public"
	case r.Authenticated && r.List != "":
		return "authenticated (list " + r.List + ")"
	case r.Authenticated:
		return "authenticated"
	default:
		return r.Relation + " " + r.Object
	}
}

// Route is one operation of the contract with its rule.
type Route struct {
	Method      string
	Path        string
	OperationID string
	Rule        Rule
}

// operationTypes are the record types a rule may name and their relations.
var operationTypes = map[string][]string{
	"pack":    {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"mod":     {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"build":   {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"version": {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"group":   {model.OwnerPerm, model.AdminPerm, model.UserPerm},
}

var (
	objectPattern = regexp.MustCompile(`^([a-z]+):(\{([a-z_]+)\}|[a-z]+)$`)
)

// parseRule reads the x-authz extension of an operation.
func parseRule(operationID string, raw any) (Rule, error) {
	values, ok := raw.(map[string]any)

	if !ok {
		return Rule{}, fmt.Errorf("operation %s has no x-authz", operationID)
	}

	known := []string{"public", "authenticated", "list", "relation", "object", "also", "session"}

	for key := range values {
		if !slices.Contains(known, key) {
			return Rule{}, fmt.Errorf("operation %s has the unknown x-authz key %s", operationID, key)
		}
	}

	rule := Rule{}

	rule.Public, _ = values["public"].(bool)
	rule.Authenticated, _ = values["authenticated"].(bool)
	rule.List, _ = values["list"].(string)
	rule.Relation, _ = values["relation"].(string)
	rule.Object, _ = values["object"].(string)
	rule.Session, _ = values["session"].(bool)

	if raw, ok := values["also"]; ok {
		items, ok := raw.([]any)

		if !ok {
			return Rule{}, fmt.Errorf("operation %s has an x-authz also that is no list", operationID)
		}

		for _, item := range items {
			entry, ok := item.(map[string]any)

			if !ok {
				return Rule{}, fmt.Errorf("operation %s has an x-authz also entry that is no rule", operationID)
			}

			check := Check{}

			check.Relation, _ = entry["relation"].(string)
			check.Object, _ = entry["object"].(string)

			if err := validateCheck(operationID, check.Relation, check.Object); err != nil {
				return Rule{}, err
			}

			rule.Also = append(rule.Also, check)
		}
	}

	switch {
	case rule.Public:
		if rule.Session {
			return Rule{}, fmt.Errorf("operation %s is public and cannot be session only", operationID)
		}

		if rule.Authenticated || rule.Relation != "" || rule.Object != "" || len(rule.Also) > 0 {
			return Rule{}, fmt.Errorf("operation %s mixes a public x-authz with more", operationID)
		}
	case rule.Authenticated:
		if rule.Relation != "" || rule.Object != "" || len(rule.Also) > 0 {
			return Rule{}, fmt.Errorf("operation %s mixes an authenticated x-authz with a relation", operationID)
		}
	default:
		if err := validateCheck(operationID, rule.Relation, rule.Object); err != nil {
			return Rule{}, err
		}
	}

	if rule.List != "" && !rule.Authenticated {
		return Rule{}, fmt.Errorf("operation %s has a list without authenticated", operationID)
	}

	return rule, nil
}

func validateCheck(operationID, relation, object string) error {
	match := objectPattern.FindStringSubmatch(object)

	if relation == "" || match == nil {
		return fmt.Errorf("operation %s has an incomplete x-authz relation or object", operationID)
	}

	if match[1] == platformType {
		if match[3] != "" || match[2] != platformName || relation != model.AdminPerm {
			return fmt.Errorf("operation %s may only ask for admin of platform:%s", operationID, platformName)
		}

		return nil
	}

	relations, ok := operationTypes[match[1]]

	if !ok || match[3] == "" {
		return fmt.Errorf("operation %s names the object %s that is not a record of the path", operationID, object)
	}

	if !slices.Contains(relations, relation) {
		return fmt.Errorf("operation %s names the unknown relation %s of %s", operationID, relation, match[1])
	}

	return nil
}

// RoutesOf lists the operations of the contract with their rules, sorted by
// path and method. An operation without a valid x-authz is an error.
func RoutesOf(spec *openapi3.T) ([]Route, error) {
	routes := []Route{}

	for pattern, item := range spec.Paths.Map() {
		for method, operation := range item.Operations() {
			rule, err := parseRule(operation.OperationID, operation.Extensions["x-authz"])

			if err != nil {
				return nil, err
			}

			if rule.Public && operation.Security != nil && len(*operation.Security) > 0 {
				return nil, fmt.Errorf("operation %s is public but declares a security", operation.OperationID)
			}

			if !rule.Public && operation.Security != nil && len(*operation.Security) == 0 {
				return nil, fmt.Errorf("operation %s drops the security without being public", operation.OperationID)
			}

			for _, check := range append([]Check{{rule.Relation, rule.Object}}, rule.Also...) {
				match := objectPattern.FindStringSubmatch(check.Object)

				if match == nil || match[3] == "" {
					continue
				}

				if !strings.Contains(pattern, "{"+match[3]+"}") {
					return nil, fmt.Errorf("operation %s names the path parameter %s that its path lacks", operation.OperationID, match[3])
				}
			}

			routes = append(routes, Route{
				Method:      method,
				Path:        pattern,
				OperationID: operation.OperationID,
				Rule:        rule,
			})
		}
	}

	slices.SortFunc(routes, func(a, b Route) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}

		return strings.Compare(a.Method, b.Method)
	})

	return routes, nil
}

// Routes lists the operations of the embedded contract.
func Routes() ([]Route, error) {
	spec, err := GetSpec()

	if err != nil {
		return nil, err
	}

	return RoutesOf(spec)
}

// authorizer holds the rules of the contract by method and route pattern.
type authorizer struct {
	routes map[string]Route
}

func newAuthorizer(routes []Route) *authorizer {
	index := make(map[string]Route, len(routes))

	for _, route := range routes {
		index[route.Method+" "+route.Path] = route
	}

	return &authorizer{routes: index}
}

// newCheckErrors registers the counter of checks the backend could not decide.
func newCheckErrors(registry *metrics.Metrics) *prometheus.CounterVec {
	if registry == nil {
		return nil
	}

	return registry.RegisterCounter(prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: registry.Namespace,
			Name:      "authz_check_errors_total",
			Help:      "Total number of authorization checks the backend could not decide.",
		},
		[]string{"relation"},
	))
}

// countCheckError counts a check the authorization backend could not decide.
func (a *API) countCheckError(relation string) {
	if a.checkErrors != nil {
		a.checkErrors.WithLabelValues(relation).Inc()
	}
}

// Authorize is the middleware of every operation of the contract: it finds the
// rule of the matched operation, loads the records of the path into the
// context and checks the rule before the handler runs.
func (a *API) Authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rctx := chi.RouteContext(ctx)

		route, ok := Route{}, false

		if rctx != nil && a.authorizer != nil {
			pattern := strings.TrimPrefix(path.Clean(rctx.RoutePattern()), a.base)
			route, ok = a.authorizer.routes[r.Method+" "+pattern]
		}

		if !ok {
			slog.Error(
				"Failed to find the authorization rule",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
			)

			a.deny(w, r, http.StatusForbidden, "Not allowed to access this resource")

			return
		}

		rule := route.Rule

		if rule.Public {
			next.ServeHTTP(w, r)

			return
		}

		principal := current.GetUser(ctx)

		if principal == nil {
			a.deny(w, r, http.StatusForbidden, "Authentication required")

			return
		}

		// Operations that hand out credentials are for sessions only.
		if rule.Session && current.GetToken(ctx) != nil {
			a.deny(w, r, http.StatusForbidden, "Access tokens cannot do that")

			return
		}

		// A read-only token narrows its owner to reads, whatever the rule says.
		if grant := current.GetToken(ctx); grant != nil && grant.Scope == model.AccessScopeRead && !safeMethod(r.Method) {
			a.deny(w, r, http.StatusForbidden, "This access token is read-only")

			return
		}

		if rule.Authenticated {
			a.serve(w, r, next, rctx)

			return
		}

		if rule.Platform() {
			if !principal.Admin {
				a.deny(w, r, http.StatusForbidden, "Only admins can access this resource")

				return
			}

			a.serve(w, r, next, rctx)

			return
		}

		// The records of the path come first, so a record that does not
		// exist answers 404 whatever the relation would have said.
		ctx, ok = a.loadResources(w, r, rctx)

		if !ok {
			return
		}

		for _, check := range append([]Check{{rule.Relation, rule.Object}}, rule.Also...) {
			if !a.allowed(w, r.WithContext(ctx), principal, check, rctx) {
				return
			}
		}

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// serve loads the records of the path and calls the handler.
func (a *API) serve(w http.ResponseWriter, r *http.Request, next http.Handler, rctx *chi.Context) {
	ctx, ok := a.loadResources(w, r, rctx)

	if !ok {
		return
	}

	next.ServeHTTP(w, r.WithContext(ctx))
}

// allowed checks one relation, it answers the request itself when denied.
func (a *API) allowed(w http.ResponseWriter, r *http.Request, principal *model.User, check Check, rctx *chi.Context) bool {
	match := objectPattern.FindStringSubmatch(check.Object)

	if match == nil {
		a.deny(w, r, http.StatusForbidden, "Not allowed to access this resource")

		return false
	}

	if match[1] == platformType {
		if principal.Admin {
			return true
		}

		a.deny(w, r, http.StatusForbidden, "Only admins can access this resource")

		return false
	}

	// Platform admins hold every relation of every record.
	if principal.Admin {
		return true
	}

	id := rctx.URLParam(match[3])

	if id == "" {
		a.deny(w, r, http.StatusForbidden, "Not allowed to access this resource")

		return false
	}

	// The loaded record names the id the tuples use, the path may hold a slug.
	id = a.recordID(r.Context(), match[1], id)

	allowed, err := a.storage.Authz().Check(
		r.Context(),
		"user:"+principal.ID,
		check.Relation,
		match[1]+":"+id,
	)

	if err != nil {
		slog.Error(
			"Failed to check authorization",
			slog.Any("error", err),
			slog.String("type", match[1]),
			slog.String("relation", check.Relation),
		)

		a.countCheckError(check.Relation)

		a.deny(w, r, http.StatusServiceUnavailable, "Failed to check authorization")

		return false
	}

	if !allowed {
		// A record the user may not see looks like one that does not exist.
		a.deny(w, r, http.StatusNotFound, fmt.Sprintf("Failed to find %s", match[1]))

		return false
	}

	return true
}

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

func (a *API) deny(w http.ResponseWriter, r *http.Request, status int, message string) {
	a.RenderNotify(w, r, Notification{
		Message: ToPtr(message),
		Status:  ToPtr(status),
	})
}

// loadResources puts the records named by the path parameters of the route
// into the context, in the order of their dependencies. It answers the request
// itself and returns false when one is missing or cannot be loaded.
func (a *API) loadResources(w http.ResponseWriter, r *http.Request, rctx *chi.Context) (context.Context, bool) {
	ctx := r.Context()

	if rctx == nil {
		return ctx, true
	}

	for _, resource := range resources {
		id := rctx.URLParam(resource.param)

		if id == "" {
			continue
		}

		next, err := resource.load(ctx, a, id)

		if err != nil {
			if errors.Is(err, resource.missing) || errors.Is(err, errParentMissing) {
				a.deny(w, r, http.StatusNotFound, "Failed to find "+resource.kind)

				return ctx, false
			}

			slog.Error(
				"Failed to load "+resource.kind,
				slog.Any("error", err),
				slog.String("action", "Authorize"),
				slog.String(resource.kind, id),
			)

			a.deny(w, r, http.StatusInternalServerError, "Failed to load "+resource.kind)

			return ctx, false
		}

		ctx = next
	}

	return ctx, true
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
		record, err := a.storage.ServiceAccounts.Show(ctx, id)

		return context.WithValue(ctx, serviceAccountContext, record), err
	}},
	{"user_id", "user", store.ErrUserNotFound, func(ctx context.Context, a *API, id string) (context.Context, error) {
		record, err := a.storage.Users.Show(ctx, id)

		return context.WithValue(ctx, userContext, record), err
	}},
}

// safeMethod tells the methods that do not change anything.
func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}
