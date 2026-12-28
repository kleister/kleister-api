package command

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/kleister/kleister-api/pkg/router"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/kleister/kleister-api/pkg/upload"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func tokenFixture(t *testing.T) (*store.Store, *config.Config, *queue.MockBroker, upload.Upload) {
	t.Helper()

	dir := t.TempDir()

	checker, err := authz.New(config.Authz{
		Driver:  "sqlite3",
		Name:    filepath.Join(dir, "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = checker.Close() })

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

	require.NoError(t, storage.Admin("root", "secret", "root@example.com", config.PasswordPolicyInitial))

	conf := config.Defaults()
	conf.Admin.Username = "root"

	return storage, conf, queue.NewMockBroker(gomock.NewController(t)), uploads
}

func TestTokenCreateOnlyPrintsTheToken(t *testing.T) {
	storage, conf, broker, uploads := tokenFixture(t)
	cfg = conf

	var out, notes bytes.Buffer

	require.NoError(t, createToken(context.Background(), storage, tokenOptions{
		Name:        "terraform",
		Scope:       "write",
		MaxLifetime: conf.Auth.Token.MaxLifetime,
	}, &out, &notes))

	secret := strings.TrimSpace(out.String())
	require.True(t, strings.HasPrefix(secret, "klt_pat_"))
	require.Equal(t, 1, strings.Count(out.String(), "\n"), "stdout is the token and a newline")
	require.NotContains(t, notes.String(), secret, "the notes never carry the secret")

	// It authenticates against the real router and is the bootstrap admin.
	handler := router.Server(conf, nil, nil, uploads, storage, broker)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/profile/self", nil)
	req.Header.Set("Authorization", "Bearer "+secret)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"username":"root"`)

	// The write scope of an admin may use the admin API.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/service-accounts", nil)
	req.Header.Set("Authorization", "Bearer "+secret)

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, "service accounts are session only")

	// Listing never shows the secret, revoking ends the token.
	var table bytes.Buffer

	require.NoError(t, listTokens(context.Background(), storage, "", &table))
	require.Contains(t, table.String(), "terraform")
	require.NotContains(t, table.String(), secret)

	owner, err := storage.Users.Show(context.Background(), "root")
	require.NoError(t, err)

	records, err := storage.Tokens.List(context.Background(), owner.ID)
	require.NoError(t, err)
	require.NoError(t, storage.Tokens.Revoke(context.Background(), owner.ID, records[0].ID))

	req = httptest.NewRequest(http.MethodGet, "/api/v1/profile/self", nil)
	req.Header.Set("Authorization", "Bearer "+secret)

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestTokenCreateCapsTheLifetimeAndScope(t *testing.T) {
	storage, conf, _, _ := tokenFixture(t)
	cfg = conf

	var out, notes bytes.Buffer

	require.NoError(t, createToken(context.Background(), storage, tokenOptions{
		Name:        "long",
		Scope:       "read",
		Expires:     10 * conf.Auth.Token.MaxLifetime,
		MaxLifetime: conf.Auth.Token.MaxLifetime,
	}, &out, &notes))

	require.Contains(t, notes.String(), "capped")

	owner, err := storage.Users.Show(context.Background(), "root")
	require.NoError(t, err)

	records, err := storage.Tokens.List(context.Background(), owner.ID)
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, "read", records[0].Scope)
	require.WithinDuration(t, time.Now().Add(conf.Auth.Token.MaxLifetime), records[0].ExpiresAt, time.Minute)
}

func TestTokenCreateRefusals(t *testing.T) {
	storage, conf, _, _ := tokenFixture(t)
	cfg = conf

	var out, notes bytes.Buffer

	require.Error(t, createToken(context.Background(), storage, tokenOptions{User: "nobody", Name: "x"}, &out, &notes))
	require.Error(t, createToken(context.Background(), storage, tokenOptions{Name: "x", Scope: "root"}, &out, &notes))
	require.Empty(t, out.String())

	conf.Admin.Username = ""
	require.Error(t, createToken(context.Background(), storage, tokenOptions{Name: "x"}, &out, &notes))
}
