package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/upload"
	"github.com/stretchr/testify/require"
)

// TestMigrationsAndTokensOnTheNetworkedDrivers runs the migrations and the
// token flows on the database the KLEISTER_API_DATABASE_* settings of
// `mise run test:container up postgres mariadb` point at, it is skipped
// without them.
func TestMigrationsAndTokensOnTheNetworkedDrivers(t *testing.T) {
	driver := os.Getenv("KLEISTER_API_DATABASE_DRIVER")

	if driver == "" || driver == "sqlite3" {
		t.Skip("no networked database configured")
	}

	dir := t.TempDir()
	ctx := context.Background()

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

	options := map[string]string{}

	if driver == "postgres" {
		options["sslmode"] = "disable"
	}

	storage, err := NewStore(
		config.Database{
			Driver:   driver,
			Address:  os.Getenv("KLEISTER_API_DATABASE_ADDRESS"),
			Port:     os.Getenv("KLEISTER_API_DATABASE_PORT"),
			Username: os.Getenv("KLEISTER_API_DATABASE_USERNAME"),
			Password: os.Getenv("KLEISTER_API_DATABASE_PASSWORD"),
			Name:     os.Getenv("KLEISTER_API_DATABASE_NAME"),
			Options:  options,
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

	// The steps go up, all the way down and up again.
	_, err = storage.Migrate(ctx)
	require.NoError(t, err)

	_, err = storage.Rollback(ctx)
	require.NoError(t, err)

	_, err = storage.Migrate(ctx)
	require.NoError(t, err)

	owner := &model.User{Username: "alice", Email: "alice@example.com", Active: true, Password: "secret"}
	require.NoError(t, storage.Users.Create(ctx, owner))
	require.Equal(t, model.UserKindUser, owner.Kind)

	record, secret, err := storage.Tokens.Create(ctx, owner, "laptop", "", time.Time{})
	require.NoError(t, err)

	_, user, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, owner.ID, user.ID)
	require.NotNil(t, stored(t, storage, record.ID).LastUsed)

	account, err := storage.Users.CreateServiceAccount(ctx, "deploy", "")
	require.NoError(t, err)

	_, saSecret, err := storage.Tokens.Create(ctx, account, "ci", "", time.Time{})
	require.NoError(t, err)

	account.Active = false
	_, err = storage.Users.UpdateServiceAccount(ctx, account)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, saSecret)
	require.ErrorIs(t, err, ErrTokenInvalid)

	// Deleting the owner removes the tokens with it.
	require.NoError(t, storage.Users.Delete(ctx, owner.ID))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)
}
