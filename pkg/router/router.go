package router

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/render"
	"github.com/go-openapi/runtime/server-middleware/docui"
	v1 "github.com/kleister/kleister-api/pkg/api/v1"
	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/handler"
	"github.com/kleister/kleister-api/pkg/health"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/middleware/header"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/kleister/kleister-api/pkg/scim"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/kleister/kleister-api/pkg/tracing"
	"github.com/kleister/kleister-api/pkg/upload"
	cgmw "github.com/oapi-codegen/nethttp-middleware"
)

// loadOperations reads the authorization rules of the contract, a variable so
// that a test can make the contract unloadable.
var loadOperations = v1.LoadOperations

// Server initializes the routing of the server. It fails when the contract or
// its authorization rules cannot be loaded, the caller must not serve then.
func Server(
	cfg *config.Config,
	registry *metrics.Metrics,
	identity *authn.Authenticator,
	issuers []authn.Issuer,
	dex http.Handler,
	uploads upload.Upload,
	storage *store.Store,
	broker queue.Broker,
) (*chi.Mux, error) {
	mux := chi.NewRouter()

	mux.Use(middleware.Timeout(60 * time.Second))
	mux.Use(middleware.RequestID)
	mux.Use(tracing.Middleware)
	mux.Use(middleware.ClientIPFromRemoteAddr)
	mux.Use(middleware.Recoverer)
	mux.Use(header.Version)
	mux.Use(header.Cache)
	mux.Use(header.Secure)
	mux.Use(header.Options)

	mux.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()

			defer func() {
				duration := time.Since(start)

				slog.Debug(
					"",
					slog.Duration("duration", duration),
					slog.String("ip", r.RemoteAddr),
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.String("request_id", middleware.GetReqID(r.Context())),
					slog.Int("size", ww.BytesWritten()),
					slog.Int("status", ww.Status()),
					slog.String("trace_id", tracing.TraceID(r.Context())),
				)
			}()

			next.ServeHTTP(ww, r)
		})
	})

	mux.Use(render.SetContentType(render.ContentTypeJSON))
	mux.Use(current.Middleware)

	var scimServer http.Handler

	if cfg.Scim.Enabled {
		srv, err := scim.New(
			scim.WithRoot(path.Join(cfg.Server.Root, "api", "scim", "v2")),
			scim.WithStore(storage.Handle()),
			scim.WithConfig(cfg.Scim),
		).Server()

		if err != nil {
			return nil, fmt.Errorf("failed to initialize the scim server: %w", err)
		}

		scimServer = srv
	}

	swagger, err := v1.GetSpec()

	if err != nil {
		return nil, fmt.Errorf("failed to load the openapi spec: %w", err)
	}

	operations, err := loadOperations(swagger)

	if err != nil {
		return nil, fmt.Errorf("failed to load the authorization of the openapi spec: %w", err)
	}

	mux.Route(cfg.Server.Root, func(root chi.Router) {
		if dex != nil {
			// The embedded issuer answers below its own path, the one of its
			// issuer URL, so the request keeps the whole path.
			root.Handle("/dex", dex)
			root.Handle("/dex/*", dex)
		}

		if scimServer != nil {
			root.Mount("/api/scim/v2", scimServer)
		}

		root.Route("/api/v1", func(r chi.Router) {
			swagger.Servers = openapi3.Servers{
				{
					URL: path.Join(
						cfg.Server.Root,
						"api",
						"v1",
					),
				},
			}

			if cfg.Server.Docs {
				r.Get("/spec", func(w http.ResponseWriter, r *http.Request) {
					render.Status(r, http.StatusOK)
					render.JSON(w, r, swagger)
				})

				r.Handle("/docs", docui.SwaggerUI(
					nil,
					docui.WithUIBasePath(
						path.Join(
							cfg.Server.Root,
							"api",
							"v1",
						),
					),
					docui.WithSpecURL(
						path.Join(
							cfg.Server.Root,
							"api",
							"v1",
							"spec",
						),
					),
				))
			}

			apiv1 := v1.New(
				cfg,
				registry,
				identity,
				issuers,
				uploads,
				storage,
				broker,
			)

			authorizer := apiv1.Authorizer(
				operations,
				path.Join(
					cfg.Server.Root,
					"api",
					"v1",
				),
			)

			v1.HandlerWithOptions(apiv1, v1.ChiServerOptions{
				BaseRouter: r.With(cgmw.OapiRequestValidatorWithOptions(
					swagger,
					&cgmw.Options{
						SilenceServersWarning: true,
						Options: openapi3filter.Options{
							AuthenticationFunc: apiv1.Authentication,
						},
						ErrorHandler: func(w http.ResponseWriter, message string, statusCode int) {
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(statusCode)

							_ = json.NewEncoder(w).Encode(v1.Notification{
								Message: v1.ToPtr(message),
								Status:  v1.ToPtr(statusCode),
							})
						},
					},
				)),
				Middlewares: []v1.MiddlewareFunc{
					authorizer.Middleware,
				},
				ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
					apiv1.RenderNotify(w, r, v1.Notification{
						Message: v1.ToPtr(err.Error()),
						Status:  v1.ToPtr(http.StatusBadRequest),
					})
				},
			})

			r.Handle("/storage/*", uploads.Handler(
				path.Join(
					cfg.Server.Root,
					"api",
					"v1",
					"storage",
				),
			))
		})

		handlers := handler.New(cfg)
		root.Get("/", handlers.Index())
		root.Get("/favicon.svg", handlers.Favicon())
		root.Get("/config.json", handlers.Config())
		root.Get("/manifest.json", handlers.Manifest())
		root.Handle("/assets/*", handlers.Assets())
		root.NotFound(handlers.Index())
	})

	return mux, nil
}

// Metrics initializes the routing of metrics and health. The readiness probe
// reports unavailable as long as any of the given checks fails.
func Metrics(
	cfg *config.Config,
	registry *metrics.Metrics,
	checks ...health.Check,
) *chi.Mux {
	mux := chi.NewRouter()

	registry.Registry.MustRegister(health.NewCollector(registry.Namespace, checks...))

	mux.Use(middleware.Timeout(60 * time.Second))
	mux.Use(middleware.RequestID)
	mux.Use(middleware.ClientIPFromRemoteAddr)
	mux.Use(middleware.Recoverer)
	mux.Use(header.Version)
	mux.Use(header.Cache)
	mux.Use(header.Secure)
	mux.Use(header.Options)

	mux.Route("/", func(root chi.Router) {
		root.Get("/metrics", registry.Handler())

		if cfg.Metrics.Pprof {
			root.Mount("/debug", middleware.Profiler())
		}

		root.Get("/healthz", health.Live())
		root.Get("/readyz", health.Ready(checks...))
	})

	return mux
}
