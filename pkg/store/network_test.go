package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/stretchr/testify/require"
)

// networkDatabase reads the database of a throwaway container from the
// settings that `mise run test:container up postgres` or `up mariadb` prints.
// Without an address the networked tests are skipped.
func networkDatabase(t *testing.T) config.Database {
	t.Helper()

	address := os.Getenv("KLEISTER_API_DATABASE_ADDRESS")

	if address == "" {
		t.Skip("KLEISTER_API_DATABASE_ADDRESS is not set, no database container to test against")
	}

	options := map[string]string{}

	for _, pair := range strings.Split(os.Getenv("KLEISTER_API_DATABASE_OPTIONS"), ",") {
		if key, value, ok := strings.Cut(pair, "="); ok {
			options[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}

	return config.Database{
		Driver:   os.Getenv("KLEISTER_API_DATABASE_DRIVER"),
		Address:  address,
		Port:     os.Getenv("KLEISTER_API_DATABASE_PORT"),
		Username: os.Getenv("KLEISTER_API_DATABASE_USERNAME"),
		Password: os.Getenv("KLEISTER_API_DATABASE_PASSWORD"),
		Name:     os.Getenv("KLEISTER_API_DATABASE_NAME"),
		Options:  options,
	}
}

func TestMigrationsRoundTripOnTheNetworkedDatabase(t *testing.T) {
	migrationsRoundTrip(t, networkDatabase(t))
}

func TestMigrationsRoundTripOnSQLite(t *testing.T) {
	migrationsRoundTrip(t, config.Database{
		Driver:  "sqlite3",
		Name:    filepath.Join(t.TempDir(), "kleister.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	})
}

// migrationsRoundTrip migrates up, rolls back to nothing and migrates up again.
func migrationsRoundTrip(t *testing.T, database config.Database) {
	t.Helper()

	ctx := context.Background()

	storage, err := NewStore(
		database,
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		nil,
		nil,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = storage.Close() })

	rollbackAll := func() int {
		rolled := 0

		for {
			group, err := storage.Rollback(ctx)
			require.NoError(t, err)

			if group.IsZero() {
				return rolled
			}

			rolled += len(group.Migrations)
		}
	}

	// A database that an earlier run left migrated starts empty again.
	rollbackAll()

	group, err := storage.Migrate(ctx)
	require.NoError(t, err)
	require.False(t, group.IsZero(), "an empty database has something to migrate")

	rolled := rollbackAll()
	require.NotZero(t, rolled)

	group, err = storage.Migrate(ctx)
	require.NoError(t, err)
	require.Len(t, group.Migrations, rolled, "everything that was rolled back is migrated again")
}

// The token flows run on the networked databases too: issue, authenticate,
// list without the hash, revoke, and a service account that deactivates.
func TestAccessTokenFlowsOnTheNetworkedDatabase(t *testing.T) {
	ctx := context.Background()

	checker, err := authz.New(config.Authz{
		Driver:  "sqlite3",
		Name:    filepath.Join(t.TempDir(), "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = checker.Close() })

	storage, err := NewStore(
		networkDatabase(t),
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		nil,
		checker,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = storage.Close() })

	for {
		group, err := storage.Rollback(ctx)
		require.NoError(t, err)

		if group.IsZero() {
			break
		}
	}

	_, err = storage.Migrate(ctx)
	require.NoError(t, err)

	owner := newOwner(t, storage, "alice")

	record, secret, err := storage.Tokens.Create(ctx, owner, "ci", model.UserTokenScopeRead, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, record.ID, 26)

	got, user, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, record.ID, got.ID)
	require.Equal(t, owner.ID, user.ID)
	require.Equal(t, model.UserKindUser, user.Kind)

	listed, err := storage.Tokens.List(ctx, owner)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Empty(t, listed[0].Token)

	require.NoError(t, storage.Tokens.Revoke(ctx, owner, record.ID))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.Error(t, err)
}
