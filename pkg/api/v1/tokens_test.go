package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/go-chi/chi/v5"
	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/authn/dex"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/middleware/current"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/store"
	cgmw "github.com/oapi-codegen/nethttp-middleware"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"golang.org/x/crypto/bcrypt"
)

// tokenStack serves the contract the way the router does: the request
// validator authenticates, Authorize decides, the real handlers answer.
type tokenStack struct {
	*authzFixture

	handler http.Handler
	admin   *model.User
	human   *model.User
	issuer  *dex.Embedded
}

// testPassword is the password of the local users of the test issuer.
const testPassword = "correct-horse-battery"

func newTokenStack(t *testing.T) *tokenStack {
	t.Helper()

	fixture := newAuthzFixture(t, "/")
	fixture.checker.EXPECT().ReadByUser(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	fixture.checker.EXPECT().Delete(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fixture.checker.EXPECT().Write(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	root := fixture.api.config.Server.Root
	*fixture.api.config = *config.Defaults()
	fixture.api.config.Server.Root = root
	fixture.api.config.Server.Host = "http://kleister.test"
	fixture.api.config.Auth.Mode = config.AuthModeEmbedded
	fixture.api.config.Auth.Dex.LocalUsers = true

	issuer, err := dex.New(context.Background(), fixture.api.config, fixture.api.storage.Handle(), dex.Options{
		PasswordGrant: true,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	require.NoError(t, err)
	t.Cleanup(issuer.Close)

	issuers, err := authn.Issuers(fixture.api.config)
	require.NoError(t, err)

	identity, err := authn.New(issuers, issuer.Client())
	require.NoError(t, err)

	fixture.api.identity = identity
	fixture.api.issuers = issuers

	spec, err := GetSpec()
	require.NoError(t, err)

	spec.Servers = openapi3.Servers{{URL: "/api/v1"}}

	mux := chi.NewRouter()
	mux.Use(current.Middleware)
	mux.Route("/api/v1", func(r chi.Router) {
		HandlerWithOptions(fixture.api, ChiServerOptions{
			BaseRouter: r.With(cgmw.OapiRequestValidatorWithOptions(spec, &cgmw.Options{
				SilenceServersWarning: true,
				Options:               openapi3filter.Options{AuthenticationFunc: fixture.api.Authentication},
				ErrorHandler: func(w http.ResponseWriter, message string, status int) {
					w.WriteHeader(status)
				},
			})),
			Middlewares: []MiddlewareFunc{authorizerOf(t, fixture.api, "/api/v1")},
		})
	})

	ctx := context.Background()
	admin := &model.User{Username: "admin", Email: "admin@example.com", Active: true, Admin: true, Password: "secret"}
	human := &model.User{Username: "alice", Email: "alice@example.com", Active: true, Password: "secret"}

	require.NoError(t, fixture.api.storage.Users.Create(ctx, admin))
	require.NoError(t, fixture.api.storage.Users.Create(ctx, human))

	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), 10)
	require.NoError(t, err)

	for _, user := range []*model.User{admin, human} {
		require.NoError(t, issuer.SetPassword(ctx, "", user.Username, user.Email, string(hash), false))
	}

	return &tokenStack{authzFixture: fixture, handler: mux, admin: admin, human: human, issuer: issuer}
}

type call struct {
	method string
	path   string
	body   any
	// session is the name of the user a session token is minted for, bearer
	// is an access token.
	session string
	bearer  string
}

func (s *tokenStack) do(t *testing.T, c call) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()

	var body bytes.Buffer

	if c.body != nil {
		require.NoError(t, json.NewEncoder(&body).Encode(c.body))
	}

	req := httptest.NewRequest(c.method, "/api/v1"+c.path, &body)
	req.Header.Set("Content-Type", "application/json")

	if c.session != "" {
		user := s.admin

		if c.session == s.human.Username {
			user = s.human
		}

		req.Header.Set("Authorization", "Bearer "+s.signIn(t, user.Email))
	}

	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}

	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)

	parsed := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &parsed)

	return rec, parsed
}

// signIn signs the user in at the issuer and returns the token it hands out.
func (s *tokenStack) signIn(t *testing.T, email string) string {
	t.Helper()

	res, err := s.issuer.Client().PostForm(s.issuer.Issuer()+"/token", url.Values{
		"grant_type": {"password"},
		"client_id":  {authn.WebClientID},
		"username":   {email},
		"password":   {testPassword},
		"scope":      {"openid email profile groups"},
	})
	require.NoError(t, err)

	defer func() { _ = res.Body.Close() }()

	var body struct {
		AccessToken string `json:"access_token"`
	}

	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	require.NotEmpty(t, body.AccessToken)

	return body.AccessToken
}

// mint creates a token of the user over the API like a signed in user does.
func (s *tokenStack) mint(t *testing.T, user string, body map[string]any) (string, string) {
	t.Helper()

	rec, parsed := s.do(t, call{method: http.MethodPost, path: "/profile/tokens", session: user, body: body})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	return parsed["token"].(string), parsed["id"].(string)
}

func TestProfileTokensShowTheSecretOnce(t *testing.T) {
	s := newTokenStack(t)

	secret, id := s.mint(t, "alice", map[string]any{"name": "laptop", "scope": "read"})
	require.True(t, strings.HasPrefix(secret, "klt_pat_"))

	rec, _ := s.do(t, call{method: http.MethodGet, path: "/profile/tokens", session: "alice"})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), secret)
	require.NotContains(t, rec.Body.String(), `"token"`)
	require.NotContains(t, rec.Body.String(), "hash")

	envelope := struct {
		Tokens []map[string]any `json:"tokens"`
	}{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	listed := envelope.Tokens
	require.Len(t, listed, 1)
	require.Equal(t, id, listed[0]["id"])
	require.Equal(t, "read", listed[0]["scope"])
	require.Equal(t, "laptop", listed[0]["name"])
	require.NotEmpty(t, listed[0]["prefix"])

	// Others never see it.
	rec, _ = s.do(t, call{method: http.MethodGet, path: "/profile/tokens", session: "admin"})
	require.JSONEq(t, `{"tokens":[]}`, rec.Body.String())

	rec, _ = s.do(t, call{method: http.MethodDelete, path: "/profile/tokens/" + id, session: "admin"})
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "Failed to find token")

	rec, _ = s.do(t, call{method: http.MethodDelete, path: "/profile/tokens/" + id, session: "alice"})
	require.Contains(t, rec.Body.String(), "Successfully revoked")

	rec, _ = s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: secret})
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestProfileTokenValidation(t *testing.T) {
	s := newTokenStack(t)

	for _, body := range []map[string]any{
		{"name": ""},
		{"name": "x", "scope": "admin"},
		{"name": "x", "expires_at": time.Now().Add(-time.Hour).Format(time.RFC3339)},
	} {
		rec, _ := s.do(t, call{method: http.MethodPost, path: "/profile/tokens", session: "alice", body: body})

		// The validator refuses a bad scope with 400, the store a name or a
		// date with 422 in the body.
		require.True(t, rec.Code == http.StatusBadRequest || strings.Contains(rec.Body.String(), "Failed to validate"), rec.Body.String())
	}
}

func TestAccessTokenAuthenticates(t *testing.T) {
	s := newTokenStack(t)

	secret, _ := s.mint(t, "alice", map[string]any{"name": "laptop"})

	rec, parsed := s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: secret})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "alice", parsed["username"])

	// A token has the rights of its owner and no more.
	rec, _ = s.do(t, call{method: http.MethodGet, path: "/service-accounts", bearer: secret})
	require.Equal(t, http.StatusForbidden, rec.Code)

	// A mistyped one, and the same one with a changed checksum, are refused.
	for _, bad := range []string{secret[:len(secret)-1] + "!", "klt_pat_nothing", secret + "x"} {
		rec, _ = s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: bad})
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	}
}

func TestAccessTokenOfAnInactiveOwnerIsRefused(t *testing.T) {
	s := newTokenStack(t)

	secret, _ := s.mint(t, "alice", map[string]any{"name": "laptop"})

	_, err := s.api.storage.Handle().NewUpdate().
		Model((*model.User)(nil)).
		Set("active = ?", false).
		Where("id = ?", s.human.ID).
		Exec(context.Background())
	require.NoError(t, err)

	rec, _ := s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: secret})
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAccessTokenOfExpiredIsRefused(t *testing.T) {
	s := newTokenStack(t)

	secret, id := s.mint(t, "alice", map[string]any{"name": "laptop", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339)})

	rec, _ := s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: secret})
	require.Equal(t, http.StatusOK, rec.Code)

	_, err := s.api.storage.Handle().NewUpdate().
		Model((*model.UserToken)(nil)).
		Set("expires_at = ?", time.Now().Add(-time.Minute).UTC()).
		Where("id = ?", id).
		Exec(context.Background())
	require.NoError(t, err)

	rec, _ = s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: secret})
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAccessTokensCannotManageTokensOrMintSessions(t *testing.T) {
	s := newTokenStack(t)

	secret, id := s.mint(t, "alice", map[string]any{"name": "laptop"})

	for _, c := range []call{
		{method: http.MethodPost, path: "/profile/tokens", body: map[string]any{"name": "again"}},
		{method: http.MethodDelete, path: "/profile/tokens/" + id},
		{method: http.MethodGet, path: "/profile/tokens"},
	} {
		c.bearer = secret
		rec, _ := s.do(t, c)
		require.Equal(t, http.StatusForbidden, rec.Code, c.path)
	}

	// The token is still there, it was not revoked by the refused call.
	rec, _ := s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: secret})
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestReadOnlyTokenNarrowsItsOwner(t *testing.T) {
	s := newTokenStack(t)

	readonly, _ := s.mint(t, "admin", map[string]any{"name": "ci", "scope": "read"})
	readwrite, _ := s.mint(t, "admin", map[string]any{"name": "deploy", "scope": "write"})

	rec, _ := s.do(t, call{method: http.MethodGet, path: "/groups", bearer: readonly})
	require.Equal(t, http.StatusOK, rec.Code)

	body := map[string]any{"name": "Staff"}

	rec, _ = s.do(t, call{method: http.MethodPost, path: "/groups", bearer: readonly, body: body})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "read only")

	rec, _ = s.do(t, call{method: http.MethodPost, path: "/groups", bearer: readwrite, body: body})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Managing service accounts is for sessions, whatever the scope.
	rec, _ = s.do(t, call{method: http.MethodGet, path: "/service-accounts", bearer: readwrite})
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestServiceAccountFlow(t *testing.T) {
	s := newTokenStack(t)

	rec, account := s.do(t, call{method: http.MethodPost, path: "/service-accounts", session: "admin", body: map[string]any{"username": "deploy", "fullname": "Deploy bot"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	id := account["id"].(string)
	require.Equal(t, true, account["active"])

	// Only platform admins manage them.
	rec, _ = s.do(t, call{method: http.MethodGet, path: "/service-accounts", session: "alice"})
	require.Equal(t, http.StatusForbidden, rec.Code)

	rec, _ = s.do(t, call{method: http.MethodPost, path: "/service-accounts/" + id + "/tokens", session: "alice", body: map[string]any{"name": "x"}})
	require.Equal(t, http.StatusForbidden, rec.Code)

	// A human user is no service account.
	rec, _ = s.do(t, call{method: http.MethodPost, path: "/service-accounts/" + s.human.ID + "/tokens", session: "admin", body: map[string]any{"name": "x"}})
	require.Contains(t, rec.Body.String(), "Failed to find service account")

	rec, created := s.do(t, call{method: http.MethodPost, path: "/service-accounts/" + id + "/tokens", session: "admin", body: map[string]any{"name": "ci"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	secret := created["token"].(string)
	tokenID := created["id"].(string)
	require.True(t, strings.HasPrefix(secret, "klt_sat_"))

	rec, listed := s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: secret})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "deploy", listed["username"])

	// A user route only addresses people, a service account id is unknown there.
	rec, _ = s.do(t, call{method: http.MethodGet, path: "/users/" + id, session: "admin"})
	require.Equal(t, http.StatusNotFound, rec.Code)

	rec, _ = s.do(t, call{method: http.MethodGet, path: "/users/deploy", session: "admin"})
	require.Equal(t, http.StatusNotFound, rec.Code)

	rec, _ = s.do(t, call{method: http.MethodGet, path: "/users/" + s.human.ID, session: "admin"})
	require.Equal(t, http.StatusOK, rec.Code)

	// Deactivating revokes access at once.
	rec, _ = s.do(t, call{method: http.MethodPut, path: "/service-accounts/" + id, session: "admin", body: map[string]any{"active": false}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec, _ = s.do(t, call{method: http.MethodGet, path: "/profile/self", bearer: secret})
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// Revoking is idempotent, the token stays unusable.
	rec, _ = s.do(t, call{method: http.MethodDelete, path: "/service-accounts/" + id + "/tokens/" + tokenID, session: "admin"})
	require.Equal(t, http.StatusOK, rec.Code)

	rec, _ = s.do(t, call{method: http.MethodDelete, path: "/service-accounts/" + id, session: "admin"})
	require.Contains(t, rec.Body.String(), "Successfully deleted")

	_, err := s.api.storage.Users.ShowServiceAccount(context.Background(), id)
	require.ErrorIs(t, err, store.ErrServiceAccountNotFound)

}

func TestHeaderAndBearerCarryTheSameCredentials(t *testing.T) {
	s := newTokenStack(t)

	secret, _ := s.mint(t, "alice", map[string]any{"name": "laptop"})

	signed := s.signIn(t, s.human.Email)

	for name, value := range map[string]string{"access token": secret, "issuer token": signed} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/profile/self", nil)
		req.Header.Set("X-API-Key", value)

		rec := httptest.NewRecorder()
		s.handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, name)
	}

	// Basic is no scheme of the contract any more.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/profile/self", nil)
	req.SetBasicAuth("alice", "secret")

	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}
