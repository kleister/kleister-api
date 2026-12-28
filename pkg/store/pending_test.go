package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/migrations"
	"github.com/stretchr/testify/require"
)

func TestPending(t *testing.T) {
	storage, err := NewStore(
		config.Database{
			Driver:  "sqlite3",
			Name:    filepath.Join(t.TempDir(), "kleister.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
		},
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		nil,
		nil,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)

	t.Cleanup(func() { _, _ = storage.Close() })

	ctx := context.Background()

	pending, err := storage.Pending(ctx)
	require.Error(t, err, "a database that was never migrated has no bookkeeping")
	require.Equal(t, len(migrations.Migrations.Sorted()), pending)

	var tables int

	require.NoError(t, storage.handle.NewRaw("SELECT count(*) FROM sqlite_master").Scan(ctx, &tables))
	require.Zero(t, tables, "looking never writes the schema")

	_, err = storage.Migrate(ctx)
	require.NoError(t, err)

	pending, err = storage.Pending(ctx)
	require.NoError(t, err)
	require.Zero(t, pending)
}
