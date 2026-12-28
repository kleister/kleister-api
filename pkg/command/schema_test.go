package command

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/stretchr/testify/require"
)

func rawStore(t *testing.T) *store.Store {
	t.Helper()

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

	return storage
}

func TestPrepareSchemaMigratesWhenEnabled(t *testing.T) {
	ctx := context.Background()
	storage := rawStore(t)

	pending, err := storage.Pending(ctx)
	require.NoError(t, err)
	require.Positive(t, pending)

	require.NoError(t, prepareSchema(ctx, storage, true, time.Second))

	pending, err = storage.Pending(ctx)
	require.NoError(t, err)
	require.Zero(t, pending)
}

func TestPrepareSchemaStartsOnACurrentSchemaWithoutWriting(t *testing.T) {
	ctx := context.Background()
	storage := rawStore(t)

	_, err := storage.Migrate(ctx)
	require.NoError(t, err)

	applied, err := appliedCount(t, storage)
	require.NoError(t, err)

	require.NoError(t, prepareSchema(ctx, storage, false, time.Second))

	again, err := appliedCount(t, storage)
	require.NoError(t, err)
	require.Equal(t, applied, again)
}

func TestPrepareSchemaWaitsAndFailsWithPendingMigrations(t *testing.T) {
	ctx := context.Background()
	storage := rawStore(t)

	err := prepareSchema(ctx, storage, false, 300*time.Millisecond)
	require.Error(t, err)
	require.ErrorContains(t, err, "kleister-api database migrate")

	// Nothing was written: the database is still not migrated at all.
	pending, err := storage.Pending(ctx)
	require.NoError(t, err)
	require.Positive(t, pending)

	var tables int

	require.NoError(t, storage.Handle().NewSelect().
		TableExpr("sqlite_master").
		ColumnExpr("count(*)").
		Scan(ctx, &tables))
	require.Zero(t, tables)
}

func TestPrepareSchemaWaitsForAJobThatMigrates(t *testing.T) {
	ctx := context.Background()
	storage := rawStore(t)

	go func() {
		time.Sleep(200 * time.Millisecond)
		_, _ = storage.Migrate(ctx)
	}()

	require.NoError(t, prepareSchema(ctx, storage, false, 20*time.Second))
}

func appliedCount(t *testing.T, storage *store.Store) (int, error) {
	t.Helper()

	var count int

	err := storage.Handle().NewSelect().
		TableExpr("bun_migrations").
		ColumnExpr("count(*)").
		Scan(context.Background(), &count)

	return count, err
}

// TestPrepareSchemaOnTheNetworkedDrivers runs the start path against the
// database the KLEISTER_API_DATABASE_* settings of `mise run test:container up
// postgres mariadb` point at, it is skipped without them. The database must be
// empty: a server that does not migrate fails first, then a job migrates and
// two servers start without writing.
func TestPrepareSchemaOnTheNetworkedDrivers(t *testing.T) {
	driver := os.Getenv("KLEISTER_API_DATABASE_DRIVER")

	if driver == "" || driver == "sqlite3" {
		t.Skip("no networked database configured")
	}

	open := func() *store.Store {
		storage, err := store.NewStore(
			config.Database{
				Driver:   driver,
				Address:  os.Getenv("KLEISTER_API_DATABASE_ADDRESS"),
				Port:     os.Getenv("KLEISTER_API_DATABASE_PORT"),
				Username: os.Getenv("KLEISTER_API_DATABASE_USERNAME"),
				Password: os.Getenv("KLEISTER_API_DATABASE_PASSWORD"),
				Name:     os.Getenv("KLEISTER_API_DATABASE_NAME"),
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

		return storage
	}

	ctx := context.Background()
	job := open()

	pending, err := job.Pending(ctx)
	require.NoError(t, err)

	if pending == 0 {
		t.Skip("the database is migrated already, use an empty one")
	}

	err = prepareSchema(ctx, open(), false, 300*time.Millisecond)
	require.ErrorContains(t, err, "kleister-api database migrate")

	require.NoError(t, prepareSchema(ctx, job, true, 30*time.Second))

	first, second := open(), open()

	require.NoError(t, prepareSchema(ctx, first, false, time.Second))
	require.NoError(t, prepareSchema(ctx, second, false, time.Second))
}
