package v1

import (
	"bytes"
	"context"
	"fmt"
	"github.com/prometheus/client_golang/prometheus"
	"image"
	"image/png"
	"log/slog"
	"mime/multipart"
	"net/http"
	"path"
	"strings"

	"github.com/disintegration/imaging"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/go-chi/render"
	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/kleister/kleister-api/pkg/token"
	"github.com/kleister/kleister-api/pkg/upload"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

//go:generate oapi-codegen --config=config.yaml ../../../openapi/v1.yaml

var (
	_ ServerInterface = (*API)(nil)

	// ErrUnsupportedImageFormat defines the error for unsupported image formats.
	ErrUnsupportedImageFormat = fmt.Errorf("unsupported avatar file format")
)

func init() {
	openapi3filter.RegisterBodyDecoder("image/jpeg", openapi3filter.FileBodyDecoder)
	openapi3filter.RegisterBodyDecoder("image/png", openapi3filter.FileBodyDecoder)
}

// New creates a new API that adds the handler implementations.
func New(
	cfg *config.Config,
	registry *metrics.Metrics,
	identity *authn.Authn,
	uploads upload.Upload,
	storage *store.Store,
	broker queue.Broker,
) *API {
	routes, err := Routes()

	if err != nil {
		// The contract is embedded, an operation without a rule is a build
		// error that the tests catch, never a state to serve in.
		slog.Error(
			"Failed to read the authorization rules",
			slog.Any("error", err),
		)
	}

	return &API{
		config:      cfg,
		registry:    registry,
		identity:    identity,
		uploads:     uploads,
		storage:     storage,
		broker:      broker,
		authorizer:  newAuthorizer(routes),
		checkErrors: newCheckErrors(registry),
		base:        path.Join("/", cfg.Server.Root, "api", "v1"),
	}
}

// API provides the http.Handler for the OpenAPI implementation.
type API struct {
	config   *config.Config
	registry *metrics.Metrics
	identity *authn.Authn
	uploads  upload.Upload
	storage  *store.Store
	broker   queue.Broker

	authorizer  *authorizer
	checkErrors *prometheus.CounterVec
	base        string
}

// RenderNotify is a helper to set a correct status for notifications.
func (a *API) RenderNotify(w http.ResponseWriter, r *http.Request, notify Notification) {
	render.Status(
		r,
		FromPtr(notify.Status),
	)

	render.JSON(
		w,
		r,
		notify,
	)
}

// Authentication provides the authentication for the OpenAPI filter.
func (a *API) Authentication(ctx context.Context, input *openapi3filter.AuthenticationInput) error {
	authenticating := &model.User{}
	scheme := input.SecuritySchemeName
	operation := input.RequestValidationInput.Route.Operation.OperationID

	logger := slog.With(
		slog.String("scheme", scheme),
		slog.String("operation", operation),
	)

	switch scheme {
	case "Header":
		header := input.RequestValidationInput.Request.Header.Get(
			input.SecurityScheme.Name,
		)

		if header == "" {
			return fmt.Errorf("missing authorization header")
		}

		t, err := token.Verify(
			a.config.Auth.Session.Secret,
			strings.TrimSpace(
				header,
			),
		)

		if err != nil {
			return fmt.Errorf("failed to parse auth token")
		}

		user, err := a.storage.Auth.ByID(
			ctx,
			t.Ident,
		)

		if err != nil {
			logger.Error(
				"Failed to find user",
				slog.Any("error", err),
				slog.String("user", t.Ident),
			)

			return fmt.Errorf("failed to find user")
		}

		logger.Debug(
			"Authentication",
			slog.String("user", t.Login),
		)

		authenticating = user

	case "Bearer":
		header := input.RequestValidationInput.Request.Header.Get(
			"Authorization",
		)

		if header == "" {
			return fmt.Errorf("missing authorization bearer")
		}

		bearer := strings.TrimSpace(
			strings.Replace(
				header,
				"Bearer",
				"",
				1,
			),
		)

		if token.IsAccess(bearer) {
			grant, owner, err := a.storage.Tokens.Authenticate(ctx, bearer)

			if err != nil {
				// The token is never logged, not even a part of it.
				logger.Warn(
					"Failed to authenticate access token",
					slog.Any("error", err),
				)

				return fmt.Errorf("failed to authenticate access token")
			}

			// The id of the token is what logs, traces and limits go by.
			logger.Debug(
				"Authentication",
				slog.String("token", grant.ID),
				slog.String("user", owner.ID),
			)

			trace.SpanFromContext(input.RequestValidationInput.Request.Context()).SetAttributes(
				attribute.String("auth.token_id", grant.ID),
			)

			current.SetToken(
				input.RequestValidationInput.Request.Context(),
				grant,
			)

			authenticating = owner

			break
		}

		t, err := token.Verify(
			a.config.Auth.Session.Secret,
			bearer,
		)

		if err != nil {
			return fmt.Errorf("failed to parse auth token")
		}

		user, err := a.storage.Auth.ByID(
			ctx,
			t.Ident,
		)

		if err != nil {
			logger.Error(
				"Failed to find user",
				slog.Any("error", err),
				slog.String("user", t.Ident),
			)

			return fmt.Errorf("failed to find user")
		}

		logger.Debug(
			"Authentication",
			slog.String("user", t.Login),
		)

		authenticating = user

	case "Basic":
		username, password, ok := input.RequestValidationInput.Request.BasicAuth()

		if !ok {
			return fmt.Errorf("missing credentials")
		}

		user, err := a.storage.Auth.ByCreds(
			ctx,
			username,
			password,
		)

		if err != nil {
			logger.Error(
				"Wrong credentials",
				slog.Any("error", err),
				slog.String("user", username),
			)

			return fmt.Errorf("wrong credentials")
		}

		logger.Debug(
			"Authentication",
			slog.String("user", username),
		)

		authenticating = user

	default:
		return fmt.Errorf("unknown security scheme: %s", scheme)
	}

	slog.Debug(
		"Authenticated",
		slog.String("username", authenticating.Username),
		slog.String("operation", operation),
	)

	current.SetUser(
		input.RequestValidationInput.Request.Context(),
		authenticating,
	)

	return nil
}

func (a *API) transformAvatar(file multipart.File) (*bytes.Buffer, error) {
	buffer := bytes.NewBuffer([]byte{})
	src, _, err := image.Decode(file)

	if err != nil {
		return buffer, fmt.Errorf("invalid file format: %w", err)
	}

	resized := imaging.Resize(
		src,
		64,
		64,
		imaging.Lanczos,
	)

	if err := png.Encode(buffer, resized); err != nil {
		return buffer, err
	}

	return buffer, nil
}

func (a *API) resizeAvatar(file multipart.File, meta *multipart.FileHeader) (*bytes.Buffer, error) {
	switch meta.Header.Get("Content-Type") {
	case "image/jpeg":
		return a.transformAvatar(file)
	case "image/png":
		return a.transformAvatar(file)
	}

	return nil, ErrUnsupportedImageFormat
}
