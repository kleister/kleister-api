package command

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func tokenStore(t *testing.T) *store.Store {
	t.Helper()

	dir := t.TempDir()

	checker, err := authz.New(config.Authz{
		Driver:  "sqlite3",
		Name:    filepath.Join(dir, "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = checker.Close() })

	storage, err := store.NewStore(
		config.Database{
			Driver:  "sqlite3",
			Name:    filepath.Join(dir, "kleister.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
		},
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		nil,
		checker,
	)
	require.NoError(t, err)

	_, err = storage.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = storage.Close() })

	_, err = storage.Migrate(context.Background())
	require.NoError(t, err)

	return storage
}

func ownerCommand(t *testing.T, args ...string) *cobra.Command {
	t.Helper()

	cmd := &cobra.Command{Use: "x"}
	cmd.Flags().String("user", "", "")
	require.NoError(t, cmd.ParseFlags(args))

	return cmd
}

func TestIssuedTokenAuthenticatesAndObeysTheCap(t *testing.T) {
	ctx := context.Background()
	storage := tokenStore(t)

	require.NoError(t, storage.Admin("root", "root@example.com"))

	previous := cfg
	cfg = config.Defaults()
	cfg.Admin.Username = "root"
	cfg.Auth.Token.MaxLifetime = time.Hour
	t.Cleanup(func() { cfg = previous })

	// Without a user the bootstrap admin owns the token.
	owner, err := tokenOwner(ctx, storage, ownerCommand(t))
	require.NoError(t, err)
	require.Equal(t, "root", owner.Username)

	secret, err := issueToken(ctx, storage, cfg, owner, "pat", "terraform", "", 0)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(secret, "klt_pat_"))

	record, user, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, "root", user.Username)
	require.Equal(t, model.UserTokenScopeWrite, record.Scope)
	require.WithinDuration(t, time.Now().Add(time.Hour), *record.ExpiresAt, time.Minute, "the default is the cap")

	_, err = issueToken(ctx, storage, cfg, owner, "pat", "long", "", 2*time.Hour)
	require.ErrorContains(t, err, "longest lifetime")

	_, err = issueToken(ctx, storage, cfg, owner, "sat", "kind", "", 0)
	require.ErrorContains(t, err, "unsupported token kind")

	_, err = issueToken(ctx, storage, cfg, owner, "pat", "bad", "admin", 0)
	require.Error(t, err)

	reader, err := issueToken(ctx, storage, cfg, owner, "pat", "ro", model.UserTokenScopeRead, time.Minute)
	require.NoError(t, err)

	_, readRecord, err := storage.Tokens.Authenticate(ctx, reader)
	require.NoError(t, err)
	require.NotNil(t, readRecord)

	// List shows the tokens without secrets, revoke ends one.
	records, err := storage.Tokens.List(ctx, owner)
	require.NoError(t, err)
	require.Len(t, records, 2)

	var out bytes.Buffer
	printTokens(&out, records)
	require.Contains(t, out.String(), "terraform")
	require.NotContains(t, out.String(), secret)

	require.NoError(t, storage.Tokens.Revoke(ctx, owner, record.ID))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.Error(t, err)

	// Unknown, inactive and service users have no tokens through the command.
	_, err = tokenOwner(ctx, storage, ownerCommand(t, "--user", "nobody"))
	require.Error(t, err)
}
