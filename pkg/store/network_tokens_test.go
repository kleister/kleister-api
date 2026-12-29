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

// The parts of the token life that depend on the dialect: the last use is
// written, a deactivated service account stops its token and deleting the owner
// removes the tokens with it.
func TestTokenLifecycleOnTheNetworkedDatabase(t *testing.T) {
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

	record, secret, err := storage.Tokens.Create(ctx, owner, "laptop", "", time.Time{})
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.NotNil(t, stored(t, storage, record.ID).LastUsed)

	account, err := storage.Users.CreateServiceAccount(ctx, "deploy", "")
	require.NoError(t, err)

	_, accountSecret, err := storage.Tokens.Create(ctx, account, "ci", "", time.Time{})
	require.NoError(t, err)

	account.Active = false
	_, err = storage.Users.UpdateServiceAccount(ctx, account)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, accountSecret)
	require.ErrorIs(t, err, ErrTokenInvalid)

	require.NoError(t, storage.Users.Delete(ctx, owner.ID))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)
}
