package dex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()

	cfg := config.Defaults()
	cfg.Server.Host = "http://kleister.test"
	cfg.Server.Root = "/"
	cfg.Auth.Mode = config.AuthModeEmbedded
	cfg.Auth.Dex.LocalUsers = true
	cfg.Auth.Dex.Storage.Driver = "memory"

	return cfg
}

func start(t *testing.T, cfg *config.Config) *Embedded {
	t.Helper()

	e, err := New(context.Background(), cfg, cfg.Database, Options{PasswordGrant: true})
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

// tokenResponse signs in with the password grant and returns the answer.
func tokenResponse(t *testing.T, e *Embedded, values url.Values) (int, map[string]any) {
	t.Helper()

	res, err := e.Client().PostForm(e.Issuer()+"/token", values)
	require.NoError(t, err)

	defer func() { _ = res.Body.Close() }()

	body := map[string]any{}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))

	return res.StatusCode, body
}

func TestExpiryReachesDex(t *testing.T) {
	cfg := testConfig(t)
	cfg.Auth.Dex.Expiry.IDTokens = 90 * time.Minute
	cfg.Auth.Dex.Expiry.RefreshIdle = time.Second
	cfg.Auth.Dex.Expiry.RefreshAbsolute = time.Hour

	e := start(t, cfg)

	hash, err := bcrypt.GenerateFromPassword([]byte("s3cret-pass"), 10)
	require.NoError(t, err)
	require.NoError(t, e.SetPassword(context.Background(), "", "root", "root@example.com", string(hash), false))

	status, body := tokenResponse(t, e, url.Values{
		"grant_type": {"password"},
		"client_id":  {authn.WebClientID},
		"username":   {"root@example.com"},
		"password":   {"s3cret-pass"},
		"scope":      {"openid email offline_access"},
	})

	require.Equal(t, http.StatusOK, status)
	require.InDelta(t, 90*60, body["expires_in"], 2)

	refresh, _ := body["refresh_token"].(string)
	require.NotEmpty(t, refresh)

	// A refresh token that stays unused for longer than refresh_idle ends.
	time.Sleep(2 * time.Second)

	status, _ = tokenResponse(t, e, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {authn.WebClientID},
		"refresh_token": {refresh},
	})

	require.Equal(t, http.StatusBadRequest, status)
}
