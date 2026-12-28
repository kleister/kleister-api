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
	"time"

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
	identity *authn.Authenticator,
	issuers []authn.Issuer,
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
		issuers:     issuers,
		admins:      authn.AdminsFrom(cfg),
		linked:      authn.NewCache[*model.User](5*time.Second, time.Now),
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
	identity *authn.Authenticator
	issuers  []authn.Issuer
	admins   authn.Admins
	linked   *authn.Cache[*model.User]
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
	scheme := input.SecuritySchemeName
	operation := input.RequestValidationInput.Route.Operation.OperationID
	request := input.RequestValidationInput.Request

	logger := slog.With(
		slog.String("scheme", scheme),
		slog.String("operation", operation),
	)

	// Both schemes carry the same two kinds of credential, a session token
	// or an access token (klt_...), they only differ in the header.
	var credential string

	switch scheme {
	case "Header":
		credential = strings.TrimSpace(request.Header.Get(input.SecurityScheme.Name))

		if credential == "" {
			return fmt.Errorf("missing authorization header")
		}

	case "Bearer":
		header := request.Header.Get("Authorization")

		if header == "" {
			return fmt.Errorf("missing authorization bearer")
		}

		credential = strings.TrimSpace(
			strings.Replace(
				header,
				"Bearer",
				"",
				1,
			),
		)

	default:
		return fmt.Errorf("unknown security scheme: %s", scheme)
	}

	var authenticating *model.User

	accessToken := token.IsAccess(credential)

	if accessToken {
		grant, owner, err := a.storage.Tokens.Authenticate(ctx, credential)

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

		trace.SpanFromContext(request.Context()).SetAttributes(
			attribute.String("auth.token_id", grant.ID),
		)

		current.SetToken(request.Context(), grant)

		authenticating = owner
	} else {
		user, err := a.authenticateIssuer(ctx, credential)

		if err != nil {
			logger.Debug(
				"Failed to authenticate token of an issuer",
				slog.Any("error", err),
			)

			return fmt.Errorf("invalid token")
		}

		authenticating = user
	}

	if !authenticating.Active {
		return fmt.Errorf("the user is not active")
	}

	if !accessToken && authenticating.Kind == model.UserKindService {
		return fmt.Errorf("service accounts authenticate with access tokens only")
	}

	slog.Debug(
		"Authenticated",
		slog.String("username", authenticating.Username),
		slog.String("operation", operation),
	)

	current.SetUser(request.Context(), authenticating)

	return nil
}

// authenticateIssuer verifies a token of an identity provider and returns the
// user it belongs to, created at the first login if the provisioning allows
// it. The result is remembered for a few seconds.
func (a *API) authenticateIssuer(ctx context.Context, raw string) (*model.User, error) {
	if a.identity == nil {
		return nil, fmt.Errorf("no identity provider is configured")
	}

	claims, err := a.identity.Verify(ctx, raw)

	if err != nil {
		return nil, err
	}

	key := claims.Issuer + "\x00" + claims.Subject

	if user, ok := a.linked.Get(key); ok {
		return user, nil
	}

	user, err := a.storage.Auth.Link(
		ctx,
		store.Identity{
			Issuer:        claims.Issuer,
			Subject:       claims.Subject,
			Username:      claims.Username,
			Email:         claims.Email,
			Fullname:      claims.Name,
			EmailVerified: claims.EmailVerified,
			Admin:         a.admins.Match(claims),
		},
		a.config.Auth.LinkOrder(),
		a.config.Auth.Provision,
	)

	if err != nil {
		return nil, err
	}

	a.linked.Set(key, user, time.Time{})

	return user, nil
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
