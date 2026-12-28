package command

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/stretchr/testify/require"
)

// The start path with the real store: the adapter of the start command, a
// database that is migrated by the start, one that only waits and one that is
// never written.
func TestPrepareSchemaWithTheStore(t *testing.T) {
	ctx := context.Background()

	storage, err := store.NewStore(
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

	m := storeMigrator{
		migrate: func(ctx context.Context) error {
			_, err := storage.Migrate(ctx)

			return err
		},
		pending: storage.Pending,
	}

	// Without the built-in migrations nothing is written and the start fails.
	err = prepareSchema(ctx, m, false, 50*time.Millisecond, 5*time.Millisecond)
	require.ErrorContains(t, err, "kleister-api database migrate")

	var tables int

	require.NoError(t, storage.Handle().NewSelect().
		TableExpr("sqlite_master").
		ColumnExpr("count(*)").
		Scan(ctx, &tables))
	require.Zero(t, tables, "waiting never writes the schema")

	// A job that migrates meanwhile releases the waiting start.
	done := make(chan error, 1)

	go func() {
		done <- prepareSchema(ctx, m, false, 20*time.Second, 10*time.Millisecond)
	}()

	require.NoError(t, prepareSchema(ctx, m, true, 20*time.Second, 10*time.Millisecond))
	require.NoError(t, <-done)

	pending, err := storage.Pending(ctx)
	require.NoError(t, err)
	require.Zero(t, pending)
}
