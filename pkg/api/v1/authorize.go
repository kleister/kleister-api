package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/prometheus/client_golang/prometheus"
)

// ExtensionAuthz is the name of the OpenAPI operation extension that carries
// the authorization rule of an operation.
const ExtensionAuthz = "x-authz"

var (
	// ErrNoAuthz is returned for an operation without an x-authz rule.
	ErrNoAuthz = errors.New("operation has no x-authz rule")

	// ErrInvalidAuthz is returned for an x-authz rule that is not valid.
	ErrInvalidAuthz = errors.New("operation has an invalid x-authz rule")

	paramPattern = regexp.MustCompile(`\{([a-z_]+)\}`)
)

// Check is a single relation that the principal must hold on an object. The
// object may reference path parameters like "project:{project_id}".
type Check struct {
	Relation string `json:"relation"`
	Object   string `json:"object"`
}

// Rule is the authorization rule of one operation as written in x-authz.
type Rule struct {
	// Public operations need neither authentication nor authorization.
	Public bool `json:"public,omitempty"`

	// Authenticated operations need a known principal and nothing more, the
	// handler scopes what the principal gets to see.
	Authenticated bool `json:"authenticated,omitempty"`

	// List names the object type a handler scopes its list to.
	List string `json:"list,omitempty"`

	// Relation and Object are the check the principal has to pass.
	Relation string `json:"relation,omitempty"`
	Object   string `json:"object,omitempty"`

	// Also lists further checks that must hold as well.
	Also []Check `json:"also,omitempty"`

	// Session operations are for interactive sessions only, an access token
	// is refused. They are the ones that hand out credentials.
	Session bool `json:"session,omitempty"`
}

// Kind describes the rule for people, as the routes command shows it.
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

// Checks returns all checks of the rule, the main one first.
func (r Rule) checks() []Check {
	if r.Relation == "" {
		return nil
	}

	return append([]Check{{Relation: r.Relation, Object: r.Object}}, r.Also...)
}

func (r Rule) validate() error {
	kinds := 0

	if r.Public {
		kinds++

		if r.Session {
			return fmt.Errorf("%w: a public operation has no session", ErrInvalidAuthz)
		}
	}

	if r.Authenticated {
		kinds++
	}

	if r.Relation != "" || r.Object != "" {
		kinds++

		if r.Relation == "" || r.Object == "" {
			return fmt.Errorf("%w: relation and object belong together", ErrInvalidAuthz)
		}
	}

	if kinds != 1 {
		return fmt.Errorf("%w: exactly one of public, authenticated or relation with object", ErrInvalidAuthz)
	}

	if r.List != "" && !r.Authenticated {
		return fmt.Errorf("%w: list needs authenticated", ErrInvalidAuthz)
	}

	for _, c := range r.checks() {
		if !strings.Contains(c.Object, ":") {
			return fmt.Errorf("%w: object %q is no type:id", ErrInvalidAuthz, c.Object)
		}
	}

	return nil
}

// Operation is one operation of the contract with its authorization rule.
type Operation struct {
	ID     string
	Method string
	Path   string
	Public bool
	Rule   Rule
	Tags   []string

	// Params are the path parameters in the order of the path.
	Params []string
}

// readOnly reports whether the operation only reads, which is what a token
// with the read scope may do.
func (o *Operation) readOnly() bool {
	if mutatingReads[o.ID] {
		return false
	}

	return o.Method == http.MethodGet || o.Method == http.MethodHead
}

// Operations is the route table of the contract keyed by "METHOD /path".
type Operations map[string]*Operation

// Lookup returns the operation of a method and a path of the contract.
func (o Operations) Lookup(method, route string) (*Operation, bool) {
	op, ok := o[strings.ToUpper(method)+" "+route]

	return op, ok
}

// Sorted returns the operations ordered by path and method.
func (o Operations) Sorted() []*Operation {
	result := make([]*Operation, 0, len(o))

	for _, op := range o {
		result = append(result, op)
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].Path != result[j].Path {
			return result[i].Path < result[j].Path
		}

		return result[i].Method < result[j].Method
	})

	return result
}

// LoadOperations reads the operations and their x-authz rules from the
// contract. It fails if an operation has no valid rule, so that no route can
// exist without an authorization decision.
func LoadOperations(spec *openapi3.T) (Operations, error) {
	result := Operations{}
	problems := []error{}

	for route, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			raw, ok := op.Extensions[ExtensionAuthz]

			if !ok {
				problems = append(problems, fmt.Errorf("%s %s (%s): %w", method, route, op.OperationID, ErrNoAuthz))

				continue
			}

			encoded, err := json.Marshal(raw)

			if err != nil {
				problems = append(problems, fmt.Errorf("%s %s (%s): %w", method, route, op.OperationID, ErrInvalidAuthz))

				continue
			}

			// A raw message of the loader is already json, anything else
			// has been marshalled above.
			if message, ok := raw.(json.RawMessage); ok {
				encoded = message
			}

			rule := Rule{}

			if err := json.Unmarshal(encoded, &rule); err != nil {
				problems = append(problems, fmt.Errorf("%s %s (%s): %w: %v", method, route, op.OperationID, ErrInvalidAuthz, err))

				continue
			}

			if err := rule.validate(); err != nil {
				problems = append(problems, fmt.Errorf("%s %s (%s): %w", method, route, op.OperationID, err))

				continue
			}

			if err := strictRule(op, method, route, encoded, rule); err != nil {
				problems = append(problems, err)

				continue
			}

			params := []string{}

			for _, match := range paramPattern.FindAllStringSubmatch(route, -1) {
				params = append(params, match[1])
			}

			result[strings.ToUpper(method)+" "+route] = &Operation{
				ID:     op.OperationID,
				Method: strings.ToUpper(method),
				Path:   route,
				Public: rule.Public,
				Rule:   rule,
				Tags:   op.Tags,
				Params: params,
			}
		}
	}

	if len(problems) > 0 {
		sort.Slice(problems, func(i, j int) bool { return problems[i].Error() < problems[j].Error() })

		return nil, errors.Join(problems...)
	}

	return result, nil
}

// Loader puts the records of the path parameters of an operation into the
// context. It returns the status and message to answer with on failure.
type Loader func(ctx context.Context, r *http.Request, op *Operation) (context.Context, int, string)

// Identify returns the id the relationship tuples use for the record of the
// given type that the loader put into the context. A path may name a record by
// a slug, the tuples always hold the id. The fallback is the value of the path.
type Identify func(ctx context.Context, kind, fallback string) string

// Authorizer enforces the x-authz rules of the contract on the request.
type Authorizer struct {
	operations Operations
	checker    authz.Checker
	loader     Loader
	identify   Identify
	base       string
	failures   *prometheus.CounterVec
}

// NewAuthorizer builds the authorization middleware for the operations. Base
// is the prefix the contract is mounted below, loader and identify may be nil.
func NewAuthorizer(
	operations Operations,
	checker authz.Checker,
	loader Loader,
	identify Identify,
	base string,
	failures *prometheus.CounterVec,
) *Authorizer {
	return &Authorizer{
		operations: operations,
		checker:    checker,
		loader:     loader,
		identify:   identify,
		base:       path.Clean("/" + base),
		failures:   failures,
	}
}

// Authorizer returns the middleware of the contract of this API, mounted
// below the given base path.
func (a *API) Authorizer(operations Operations, base string) *Authorizer {
	resolver := NewResolver(a.resources(), isNotFound)

	return NewAuthorizer(operations, a.storage.Authz(), resolver.Load, resolver.Identify, base, a.failures)
}

// authzFailures registers the counter of authorization questions the backend
// could not answer. The middleware and the listings share it.
func authzFailures(registry *metrics.Metrics) *prometheus.CounterVec {
	if registry == nil {
		return nil
	}

	return registry.RegisterCounter(prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: registry.Namespace,
			Name:      "authz_check_errors_total",
			Help:      "Total number of authorization checks that failed to decide, by relation. Such a request is refused.",
		},
		[]string{"relation"},
	))
}

// undecidable answers 503 and counts the failure when the error says that the
// authorization backend left a question open, as the middleware does for a
// check. It reports whether it has answered.
func (a *API) undecidable(w http.ResponseWriter, r *http.Request, err error) bool {
	if !errors.Is(err, authz.ErrUndecidable) {
		return false
	}

	slog.Error(
		"Failed to decide authorization",
		slog.Any("error", err),
	)

	if a.failures != nil {
		a.failures.WithLabelValues("list").Inc()
	}

	a.RenderNotify(w, r, Notification{
		Message: ToPtr("Failed to check authorization"),
		Status:  ToPtr(http.StatusServiceUnavailable),
	})

	return true
}

func (z *Authorizer) respond(w http.ResponseWriter, r *http.Request, status int, message string) {
	render.Status(r, status)

	render.JSON(w, r, Notification{
		Message: ToPtr(message),
		Status:  ToPtr(status),
	})
}

// Middleware is applied to every route of the contract.
func (z *Authorizer) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		route := strings.TrimPrefix(chi.RouteContext(ctx).RoutePattern(), z.base)
		op, ok := z.operations.Lookup(r.Method, route)

		if !ok {
			slog.Error(
				"Refused a route without an operation in the contract",
				slog.String("method", r.Method),
				slog.String("route", route),
			)

			z.respond(w, r, http.StatusForbidden, "You are not allowed to access the resource")

			return
		}

		if op.Public {
			next.ServeHTTP(w, r)

			return
		}

		principal := current.GetUser(ctx)

		if principal == nil {
			z.respond(w, r, http.StatusUnauthorized, "Authentication is required")

			return
		}

		if access := current.GetToken(ctx); access != nil {
			if op.Rule.Session {
				z.respond(w, r, http.StatusForbidden, "Access tokens cannot do that")

				return
			}

			if access.Scope == model.UserTokenScopeRead && !op.readOnly() {
				z.respond(w, r, http.StatusForbidden, "The access token is read only")

				return
			}
		}

		// Platform rules do not look at records, a stranger learns nothing
		// about their existence.
		if op.Rule.Object == PlatformObject && !principal.Admin {
			z.respond(w, r, http.StatusForbidden, "Only admins can access this resource")

			return
		}

		// The records of the path come first, so a record that does not exist
		// answers 404 whatever the relation would have said.
		if z.loader != nil && len(op.Params) > 0 {
			loaded, status, message := z.loader(ctx, r, op)

			if status != 0 {
				z.respond(w, r, status, message)

				return
			}

			ctx = loaded
			r = r.WithContext(ctx)
		}

		for _, check := range op.Rule.checks() {
			object := paramPattern.ReplaceAllStringFunc(check.Object, func(match string) string {
				return chi.URLParam(r, match[1:len(match)-1])
			})

			if kind, id, found := strings.Cut(object, ":"); found && z.identify != nil {
				object = kind + ":" + z.identify(ctx, kind, id)
			}

			if object == PlatformObject {
				if !principal.Admin {
					z.respond(w, r, http.StatusForbidden, "Only admins can access this resource")

					return
				}

				continue
			}

			if principal.Admin {
				continue
			}

			allowed, err := z.checker.Check(
				ctx,
				"user:"+principal.ID,
				check.Relation,
				object,
			)

			if err != nil {
				slog.Error(
					"Failed to check authorization",
					slog.Any("error", err),
					slog.String("operation", op.ID),
				)

				if z.failures != nil {
					z.failures.WithLabelValues(check.Relation).Inc()
				}

				z.respond(w, r, http.StatusServiceUnavailable, "Failed to check authorization")

				return
			}

			if !allowed {
				z.respond(w, r, http.StatusNotFound, "Failed to find the resource")

				return
			}
		}

		next.ServeHTTP(w, r)
	})
}
