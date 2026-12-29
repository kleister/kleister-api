//go:build database

package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/require"
)

// Two servers that start with database.migrate=false find a database that the
// migrate command prepared, and one that was not prepared reports what is
// missing instead of changing it.
func TestServersWithoutMigrationsOnTheNetworkedDatabase(t *testing.T) {
	ctx := context.Background()
	database := networkDatabase(t)

	open := func() *Store {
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

		return storage
	}

	command := open()

	for {
		group, err := command.Rollback(ctx)
		require.NoError(t, err)

		if group.IsZero() {
			break
		}
	}

	authzConfig := config.Authz{
		Driver:   database.Driver,
		Address:  database.Address,
		Port:     database.Port,
		Username: database.Username,
		Password: database.Password,
		Name:     database.Name,
		Options:  database.Options,
	}

	// OpenFGA does not support MariaDB, its datastore is a file there.
	if database.Driver == "mariadb" {
		authzConfig = config.Authz{
			Driver:  "sqlite3",
			Name:    filepath.Join(t.TempDir(), "authz.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
		}
	}

	// Not prepared: nothing is applied by looking.
	unprepared, _ := open().Pending(ctx)
	require.NotZero(t, unprepared)

	// What the migrate command does.
	_, err := command.Migrate(ctx)
	require.NoError(t, err)

	checker, err := authz.New(authzConfig)
	require.NoError(t, err)
	require.NoError(t, checker.Close())

	// Two servers, started together, only look.
	for range 2 {
		pending, err := open().Pending(ctx)
		require.NoError(t, err)
		require.Zero(t, pending)

		server, err := authz.New(authzConfig, authz.WithoutMigrations(5*time.Second))
		require.NoError(t, err)
		require.NoError(t, server.Ready(ctx))
		require.NoError(t, server.Close())
	}
}
