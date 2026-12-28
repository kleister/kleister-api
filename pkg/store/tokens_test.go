package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/token"
	"github.com/stretchr/testify/require"
)

func newTokenOwner(t *testing.T, storage *Store, username string) *model.User {
	t.Helper()

	owner := &model.User{Username: username, Email: username + "@example.com", Active: true, Password: "secret"}
	require.NoError(t, storage.Users.Create(context.Background(), owner))

	return owner
}

func TestAccessTokenLifecycle(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)
	owner := newTokenOwner(t, storage, "alice")

	record, secret, err := storage.Tokens.Create(ctx, owner, CreateParams{Name: "laptop"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(secret, "klt_pat_"))
	require.Equal(t, model.AccessScopeWrite, record.Scope)
	require.NotContains(t, record.Hash, secret)
	require.Equal(t, token.HashAccess(secret), record.Hash)

	// The secret is nowhere in the database, only its hash.
	listed, err := storage.Tokens.List(ctx, owner.ID)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, record.ID, listed[0].ID)
	require.NotEqual(t, secret, listed[0].Hash)
	require.NotContains(t, listed[0].Hint, secret[16:])

	grant, user, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, record.ID, grant.ID)
	require.Equal(t, owner.ID, user.ID)

	require.NoError(t, storage.Tokens.Revoke(ctx, owner.ID, record.ID))
	require.ErrorIs(t, storage.Tokens.Revoke(ctx, owner.ID, record.ID), ErrTokenNotFound)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)

	listed, err = storage.Tokens.List(ctx, owner.ID)
	require.NoError(t, err)
	require.Empty(t, listed)
}

func TestAccessTokenRefusals(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)
	owner := newTokenOwner(t, storage, "alice")
	other := newTokenOwner(t, storage, "bob")

	record, secret, err := storage.Tokens.Create(ctx, owner, CreateParams{Name: "laptop"})
	require.NoError(t, err)

	t.Run("unknown and malformed", func(t *testing.T) {
		unknown, err := token.NewAccess(token.AccessKindUser)
		require.NoError(t, err)

		for _, value := range []string{"", "klt_pat_x", unknown, secret + "x"} {
			_, _, err := storage.Tokens.Authenticate(ctx, value)
			require.ErrorIs(t, err, ErrTokenInvalid)
		}
	})

	t.Run("expired", func(t *testing.T) {
		_, err := storage.Handle().NewUpdate().
			Model((*model.AccessToken)(nil)).
			Set("expires_at = ?", time.Now().Add(-time.Minute).UTC()).
			Where("id = ?", record.ID).
			Exec(ctx)
		require.NoError(t, err)

		_, _, err = storage.Tokens.Authenticate(ctx, secret)
		require.ErrorIs(t, err, ErrTokenInvalid)

		_, err = storage.Handle().NewUpdate().
			Model((*model.AccessToken)(nil)).
			Set("expires_at = ?", time.Now().Add(time.Hour).UTC()).
			Where("id = ?", record.ID).
			Exec(ctx)
		require.NoError(t, err)

		_, _, err = storage.Tokens.Authenticate(ctx, secret)
		require.NoError(t, err)
	})

	t.Run("owner deactivated", func(t *testing.T) {
		owner.Active = false
		require.NoError(t, storage.Users.Update(ctx, owner))

		_, _, err := storage.Tokens.Authenticate(ctx, secret)
		require.ErrorIs(t, err, ErrTokenInvalid)

		// Deactivation revoked the tokens for good, activating does not undo it.
		owner.Active = true
		require.NoError(t, storage.Users.Update(ctx, owner))

		_, _, err = storage.Tokens.Authenticate(ctx, secret)
		require.ErrorIs(t, err, ErrTokenInvalid)
	})

	t.Run("owner gone", func(t *testing.T) {
		_, secret, err := storage.Tokens.Create(ctx, other, CreateParams{Name: "x"})
		require.NoError(t, err)

		require.NoError(t, storage.Users.Delete(ctx, other.ID))

		_, _, err = storage.Tokens.Authenticate(ctx, secret)
		require.ErrorIs(t, err, ErrTokenInvalid)
	})
}

func TestAccessTokenIsScopedToItsOwner(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)
	alice := newTokenOwner(t, storage, "alice")
	bob := newTokenOwner(t, storage, "bob")

	record, _, err := storage.Tokens.Create(ctx, alice, CreateParams{Name: "laptop"})
	require.NoError(t, err)

	require.ErrorIs(t, storage.Tokens.Revoke(ctx, bob.ID, record.ID), ErrTokenNotFound)

	listed, err := storage.Tokens.List(ctx, bob.ID)
	require.NoError(t, err)
	require.Empty(t, listed)
}

func TestAccessTokenValidation(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)
	owner := newTokenOwner(t, storage, "alice")

	for name, params := range map[string]CreateParams{
		"no name":      {Name: ""},
		"bad scope":    {Name: "x", Scope: "admin"},
		"expired":      {Name: "x", ExpiresAt: time.Now().Add(-time.Hour)},
		"name too big": {Name: strings.Repeat("x", 300)},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := storage.Tokens.Create(ctx, owner, params)
			require.Error(t, err)
		})
	}

	record, _, err := storage.Tokens.Create(ctx, owner, CreateParams{Name: "ci", Scope: model.AccessScopeRead, ExpiresAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	require.Equal(t, model.AccessScopeRead, record.Scope)
	require.False(t, record.ExpiresAt.IsZero())
}

func TestAccessTokenLastUsedIsDebounced(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)
	owner := newTokenOwner(t, storage, "alice")

	record, secret, err := storage.Tokens.Create(ctx, owner, CreateParams{Name: "laptop"})
	require.NoError(t, err)
	require.True(t, record.LastUsedAt.IsZero())

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)

	first := lastUsed(t, storage, record.ID)
	require.False(t, first.IsZero())

	// A second use inside the window writes nothing.
	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.True(t, first.Equal(lastUsed(t, storage, record.ID)))

	// Outside the window it does.
	old := time.Now().Add(-2 * time.Hour).UTC()
	_, err = storage.Handle().NewUpdate().
		Model((*model.AccessToken)(nil)).
		Set("last_used_at = ?", old).
		Where("id = ?", record.ID).
		Exec(ctx)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.True(t, lastUsed(t, storage, record.ID).After(old.Add(time.Hour)))
}

func lastUsed(t *testing.T, storage *Store, id string) time.Time {
	t.Helper()

	record := &model.AccessToken{}
	require.NoError(t, storage.Handle().NewSelect().Model(record).Where("id = ?", id).Scan(context.Background()))

	return record.LastUsedAt
}

func TestServiceAccounts(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)

	account := &model.User{Username: "deploy", Password: "ignored", Admin: true}
	require.NoError(t, storage.ServiceAccounts.Create(ctx, account))
	require.Equal(t, model.UserKindService, account.Kind)
	require.True(t, account.Active)
	require.False(t, account.Admin, "a service account is no platform admin from the start")
	require.Empty(t, account.Hashword)

	human := newTokenOwner(t, storage, "alice")

	_, err := storage.ServiceAccounts.Show(ctx, human.ID)
	require.ErrorIs(t, err, ErrServiceAccountNotFound)

	listed, total, err := storage.ServiceAccounts.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "deploy", listed[0].Username)

	// It cannot sign in with a password, not even an empty one.
	for _, password := range []string{"", "ignored"} {
		_, err = storage.Auth.ByCreds(ctx, "deploy", password)
		require.Error(t, err)
	}

	record, secret, err := storage.Tokens.Create(ctx, account, CreateParams{Name: "ci"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(secret, "klt_sat_"))
	require.Equal(t, token.AccessKindService, record.Kind)

	_, owner, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, account.ID, owner.ID)

	// Deactivating revokes access at once.
	account.Active = false
	require.NoError(t, storage.ServiceAccounts.Update(ctx, account))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)

	require.NoError(t, storage.ServiceAccounts.Delete(ctx, "deploy"))
	_, err = storage.ServiceAccounts.Show(ctx, "deploy")
	require.ErrorIs(t, err, ErrServiceAccountNotFound)
}

func TestHumanKindAndTokenKindMustMatch(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)

	account := &model.User{Username: "deploy"}
	require.NoError(t, storage.ServiceAccounts.Create(ctx, account))

	_, secret, err := storage.Tokens.Create(ctx, account, CreateParams{Name: "ci"})
	require.NoError(t, err)

	// The owner turned into a human user: the service token stops working.
	_, err = storage.Handle().NewUpdate().
		Model((*model.User)(nil)).
		Set("kind = ?", model.UserKindHuman).
		Where("id = ?", account.ID).
		Exec(ctx)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)
}

func TestAccessTokenMaxLifetime(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)
	owner := newTokenOwner(t, storage, "alice")

	// Without a date the token ends at the longest lifetime.
	record, _, err := storage.Tokens.Create(ctx, owner, CreateParams{Name: "default", MaxLifetime: 24 * time.Hour})
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(24*time.Hour), record.ExpiresAt, time.Minute)

	// A date beyond it is refused, one inside is kept.
	_, _, err = storage.Tokens.Create(ctx, owner, CreateParams{Name: "long", MaxLifetime: 24 * time.Hour, ExpiresAt: time.Now().Add(48 * time.Hour)})
	require.Error(t, err)

	record, _, err = storage.Tokens.Create(ctx, owner, CreateParams{Name: "short", MaxLifetime: 24 * time.Hour, ExpiresAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(time.Hour), record.ExpiresAt, time.Minute)
}
