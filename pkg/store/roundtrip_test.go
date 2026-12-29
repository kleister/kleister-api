package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/require"
)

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
