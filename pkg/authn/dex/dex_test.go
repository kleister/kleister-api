package dex

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/authn"
	dexstore "github.com/kleister/kleister-api/pkg/authn/dex/store"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"github.com/uptrace/bun/driver/sqliteshim"
	"golang.org/x/crypto/bcrypt"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()

	cfg := config.Defaults()
	cfg.Server.Host = "http://kleister.test"
	cfg.Server.Root = "/"
	cfg.Auth.Mode = config.AuthModeEmbedded
	cfg.Auth.Dex.LocalUsers = true

	return cfg
}

// testDB is an empty SQLite database with the table of the storage.
func testDB(t *testing.T) *bun.DB {
	t.Helper()

	sqldb, err := sql.Open(sqliteshim.ShimName, "file:"+filepath.Join(t.TempDir(), "dex.sqlite3")+"?_pragma=busy_timeout(5000)")
	require.NoError(t, err)

	db := bun.NewDB(sqldb, sqlitedialect.New())
	t.Cleanup(func() { _ = db.Close() })

	require.NoError(t, dexstore.CreateTable(context.Background(), db))

	return db
}

func start(t *testing.T, cfg *config.Config) *Embedded {
	t.Helper()

	e, err := New(context.Background(), cfg, testDB(t), Options{PasswordGrant: true})
	require.NoError(t, err)
	t.Cleanup(e.Close)

	return e
}

func login(t *testing.T, e *Embedded, email, password string) (id, access string) {
	t.Helper()

	res, err := e.Client().PostForm(e.Issuer()+"/token", url.Values{
		"grant_type": {"password"},
		"client_id":  {authn.WebClientID},
		"username":   {email},
		"password":   {password},
		"scope":      {"openid email profile groups"},
	})
	require.NoError(t, err)

	defer func() { _ = res.Body.Close() }()

	var body struct {
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}

	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	require.Empty(t, body.Error)

	return body.IDToken, body.AccessToken
}

func TestLocalUserSignsInAndTheTokensVerify(t *testing.T) {
	cfg := testConfig(t)
	e := start(t, cfg)

	hash, err := bcrypt.GenerateFromPassword([]byte("s3cret-pass"), 10)
	require.NoError(t, err)
	require.NoError(t, e.SetPassword(context.Background(), "", "root", "root@example.com", string(hash), false))

	issuers, err := authn.Issuers(cfg)
	require.NoError(t, err)

	auth, err := authn.New(issuers, e.Client())
	require.NoError(t, err)

	id, access := login(t, e, "root@example.com", "s3cret-pass")

	for name, raw := range map[string]string{"id token": id, "access token": access} {
		t.Run(name, func(t *testing.T) {
			claims, err := auth.Verify(context.Background(), raw)
			require.NoError(t, err)
			require.Equal(t, e.Issuer(), claims.Issuer)
			require.Equal(t, "root@example.com", claims.Email)
			require.True(t, claims.EmailVerified)
			require.NotEmpty(t, claims.Subject)
		})
	}

	res, err := e.Client().PostForm(e.Issuer()+"/token", url.Values{
		"grant_type": {"password"}, "client_id": {authn.WebClientID},
		"username": {"root@example.com"}, "password": {"wrong"}, "scope": {"openid"},
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, res.StatusCode)
}

func TestPasswordPolicyInitialKeepsTheOldPassword(t *testing.T) {
	e := start(t, testConfig(t))
	ctx := context.Background()

	old, _ := bcrypt.GenerateFromPassword([]byte("old-password"), 10)
	fresh, _ := bcrypt.GenerateFromPassword([]byte("new-password"), 10)

	require.NoError(t, e.SetPassword(ctx, "", "root", "root@example.com", string(old), false))
	require.NoError(t, e.SetPassword(ctx, "", "root", "root@example.com", string(fresh), false))

	_, access := login(t, e, "root@example.com", "old-password")
	require.NotEmpty(t, access)

	require.NoError(t, e.SetPassword(ctx, "", "root", "root@example.com", string(fresh), true))

	_, access = login(t, e, "root@example.com", "new-password")
	require.NotEmpty(t, access)
}

func TestConnectorsMapTheProviders(t *testing.T) {
	cfg := testConfig(t)
	cfg.Auth.Providers = []config.AuthProvider{
		{Driver: "github", Name: "gh", ClientID: "id", ClientSecret: "s"},
		{Driver: "oidc", Name: "kc", Display: "Keycloak", ClientID: "id", ClientSecret: "s", Endpoints: config.AuthEndpoints{Issuer: "https://kc.example.com/realms/x"}},
		{Driver: "entraid", Name: "ms", ClientID: "id", ClientSecret: "s", Tenant: "tenant"},
		{Driver: "gitea", Name: "gt", ClientID: "id", ClientSecret: "s", Endpoints: config.AuthEndpoints{Auth: "https://git.example.com/login/oauth/authorize"}},
	}
	cfg.Auth.Dex.Connectors = []config.AuthDexConnector{{Type: "ldap", ID: "corp", Name: "Corp", Config: map[string]any{"host": "ldap:389"}}}

	list, err := Connectors(cfg, "http://kleister.test/dex")
	require.NoError(t, err)
	require.Len(t, list, 5)

	types := map[string]string{}

	for _, c := range list {
		types[c.ID] = c.Type
	}

	require.Equal(t, map[string]string{"gh": "github", "kc": "oidc", "ms": "microsoft", "gt": "gitea", "corp": "ldap"}, types)
	require.Contains(t, string(list[1].Config), "http://kleister.test/dex/callback")
	require.Contains(t, string(list[3].Config), "https://git.example.com")

	// The connectors have to be accepted by Dex itself.
	e := start(t, cfg)
	require.NotNil(t, e.Handler())

	cfg.Auth.Providers = []config.AuthProvider{{Driver: "gitea", Name: "gt", ClientID: "id", ClientSecret: "s"}}
	_, err = Connectors(cfg, "x")
	require.ErrorContains(t, err, "endpoints.auth")

}

// token requests tokens with a grant and returns the answer.
func token(t *testing.T, e *Embedded, form url.Values) (int, map[string]any) {
	t.Helper()

	form.Set("client_id", authn.WebClientID)

	res, err := e.Client().PostForm(e.Issuer()+"/token", form)
	require.NoError(t, err)

	defer func() { _ = res.Body.Close() }()

	body := map[string]any{}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))

	return res.StatusCode, body
}

func signedIn(t *testing.T, e *Embedded) map[string]any {
	t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte("correct-horse"), 10)
	require.NoError(t, err)
	require.NoError(t, e.SetPassword(context.Background(), "", "ada", "ada@example.com", string(hash), false))

	status, body := token(t, e, url.Values{
		"grant_type": {"password"},
		"username":   {"ada@example.com"},
		"password":   {"correct-horse"},
		"scope":      {"openid email offline_access"},
	})
	require.Equal(t, http.StatusOK, status)

	return body
}

// The lifetime of a session comes from auth.dex.expiry.
func TestExpiryReachesDex(t *testing.T) {
	cfg := testConfig(t)
	cfg.Auth.Dex.Expiry.IDTokens = 2 * time.Hour

	e := start(t, cfg)
	body := signedIn(t, e)

	require.InDelta(t, 7200, body["expires_in"], 5)

	status, _ := token(t, e, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {body["refresh_token"].(string)},
	})
	require.Equal(t, http.StatusOK, status, "the default policy keeps the session")
}

func TestShortRefreshLifetimeEndsTheSession(t *testing.T) {
	cfg := testConfig(t)
	cfg.Auth.Dex.Expiry.RefreshIdle = time.Second
	cfg.Auth.Dex.Expiry.RefreshAbsolute = time.Second

	e := start(t, cfg)
	body := signedIn(t, e)

	time.Sleep(2 * time.Second)

	status, _ := token(t, e, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {body["refresh_token"].(string)},
	})
	require.NotEqual(t, http.StatusOK, status)
}

// A restart keeps the signing keys and the sessions, they live in the database.
func TestSessionsSurviveARestart(t *testing.T) {
	cfg := testConfig(t)
	db := testDB(t)

	first, err := New(context.Background(), cfg, db, Options{PasswordGrant: true})
	require.NoError(t, err)

	body := signedIn(t, first)
	idToken := body["id_token"].(string)
	refresh := body["refresh_token"].(string)

	first.Close()

	second, err := New(context.Background(), cfg, db, Options{PasswordGrant: true})
	require.NoError(t, err)
	t.Cleanup(second.Close)

	// The refresh token of the first run still works.
	status, renewed := token(t, second, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
	})
	require.Equal(t, http.StatusOK, status)
	require.NotEmpty(t, renewed["id_token"])

	// And the id token it signed is still verified by the keys of the second.
	issuers, err := authn.Issuers(cfg)
	require.NoError(t, err)

	identity, err := authn.New(issuers, second.Client())
	require.NoError(t, err)

	_, err = identity.Verify(context.Background(), idToken)
	require.NoError(t, err)
}

// The look of the login pages is the project's: its name, its logo and its
// favicon, served from the Dex mount, and no setting exists for them.
func TestLoginPagesCarryTheBrand(t *testing.T) {
	e := start(t, testConfig(t))

	get := func(path string) (*http.Response, string) {
		res, err := e.Client().Get(e.Issuer() + path)
		require.NoError(t, err)

		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())

		return res, string(body)
	}

	for _, path := range []string{"/theme/logo.svg", "/theme/favicon.svg"} {
		res, body := get(path)
		require.Equal(t, http.StatusOK, res.StatusCode, path)
		require.Contains(t, res.Header.Get("Content-Type"), "image/svg+xml", path)
		require.Contains(t, body, "<svg", path)
		require.NotContains(t, body, "<image", path)
	}

	res, html := get("/auth?client_id=" + authn.WebClientID + "&response_type=code&scope=openid&state=x&redirect_uri=" + url.QueryEscape(strings.TrimSuffix(e.Issuer(), "/dex")+"/auth/callback"))
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Contains(t, html, "<title>"+Name+"</title>")
	require.Contains(t, html, "theme/logo.svg")
	require.Contains(t, html, "theme/favicon.svg")
}

func TestNoSettingForTheLook(t *testing.T) {
	for _, key := range config.Keys() {
		require.NotContains(t, key, "theme")
		require.NotContains(t, key, "logo")
		require.NotContains(t, key, "favicon")
	}
}
