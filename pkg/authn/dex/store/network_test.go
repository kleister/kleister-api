//go:build database

package store_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/dexidp/dex/storage"
	"github.com/dexidp/dex/storage/conformance"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"

	"github.com/kleister/kleister-api/pkg/authn/dex/store"
	repo "github.com/kleister/kleister-api/pkg/config"
	repostore "github.com/kleister/kleister-api/pkg/store"
)

// networkDB opens the database of a container as `mise run test:container`
// describes it, without an address the networked tests are skipped.
func networkDB(t *testing.T) *bun.DB {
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

	database, err := repostore.NewStore(
		repo.Database{
			Driver:   os.Getenv("KLEISTER_API_DATABASE_DRIVER"),
			Address:  address,
			Port:     os.Getenv("KLEISTER_API_DATABASE_PORT"),
			Username: os.Getenv("KLEISTER_API_DATABASE_USERNAME"),
			Password: os.Getenv("KLEISTER_API_DATABASE_PASSWORD"),
			Name:     os.Getenv("KLEISTER_API_DATABASE_NAME"),
			Options:  options,
		},
		repo.Scim{},
		repo.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		nil,
		nil,
	)
	require.NoError(t, err)

	_, err = database.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = database.Close() })

	return database.Handle()
}

func TestConformanceOnTheNetworkedDatabase(t *testing.T) {
	db := networkDB(t)

	// The database is shared with the tests of the migrations, which run after
	// this package: leave the table as it was found, absent or created.
	_, probe := db.NewSelect().ColumnExpr("1").Table(store.Table).Limit(1).Exec(context.Background())

	t.Cleanup(func() {
		_ = store.DropTable(context.Background(), db)

		if probe == nil {
			_ = store.CreateTable(context.Background(), db)
		}
	})

	// Every test starts with an empty table.
	newStorage := func(t *testing.T) storage.Storage {
		require.NoError(t, store.DropTable(context.Background(), db))
		require.NoError(t, store.CreateTable(context.Background(), db))

		return store.New(db)
	}

	conformance.RunTests(t, newStorage)
	conformance.RunTransactionTests(t, newStorage)
	conformance.RunConcurrencyTests(t, newStorage)
}
