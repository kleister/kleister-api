package store

import (
	"context"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/model"
	"github.com/stretchr/testify/require"
)

func newOwner(t *testing.T, storage *Store, username string) *model.User {
	t.Helper()

	owner := &model.User{
		Username: username,
		Email:    username + "@example.com",
		Active:   true,
	}
	require.NoError(t, storage.Users.Create(context.Background(), owner))

	return owner
}

func TestAccessTokenIsStoredAsHashOnly(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")

	record, secret, err := storage.Tokens.Create(ctx, owner, "ci", "", time.Time{})
	require.NoError(t, err)
	require.NotEmpty(t, secret)
	require.Equal(t, model.UserTokenScopeWrite, record.Scope)
	require.NotEqual(t, secret, record.Token)
	require.Len(t, record.Token, 64)

	listed, err := storage.Tokens.List(ctx, owner)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Empty(t, listed[0].Token, "the hash does not leave the store")
	require.Equal(t, "ci", listed[0].Name)
	require.Equal(t, secret[:14], listed[0].Prefix)
}

func TestAuthenticateWithAnAccessToken(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")

	record, secret, err := storage.Tokens.Create(ctx, owner, "ci", model.UserTokenScopeRead, time.Now().Add(time.Hour))
	require.NoError(t, err)

	got, user, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, record.ID, got.ID)
	require.Equal(t, owner.ID, user.ID)
	require.Equal(t, model.UserTokenScopeRead, got.Scope)
	require.Empty(t, got.Token)
}

func TestAuthenticateRefusesWhatIsNotValid(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")

	_, secret, err := storage.Tokens.Create(ctx, owner, "ci", "", time.Time{})
	require.NoError(t, err)

	_, other, err := storage.Tokens.Create(ctx, owner, "other", "", time.Time{})
	require.NoError(t, err)

	for name, text := range map[string]string{
		"garbage": "klt_nope",
		"empty":   "",
		"jwt":     "eyJhbGciOiJIUzI1NiJ9.e30.x",
	} {
		_, _, err := storage.Tokens.Authenticate(ctx, text)
		require.ErrorIs(t, err, ErrTokenInvalid, name)
	}

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.NotEqual(t, secret, other)
}

func TestExpiredTokenIsRefused(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")

	_, secret, err := storage.Tokens.Create(ctx, owner, "old", "", time.Now().Add(-time.Minute))
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)
}

func TestRevokedTokenIsRefusedAtOnce(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")

	record, secret, err := storage.Tokens.Create(ctx, owner, "ci", "", time.Time{})
	require.NoError(t, err)

	require.NoError(t, storage.Tokens.Revoke(ctx, owner, record.ID))
	require.NoError(t, storage.Tokens.Revoke(ctx, owner, record.ID), "revoking twice is fine")

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)

	listed, err := storage.Tokens.List(ctx, owner)
	require.NoError(t, err)
	require.Empty(t, listed)
}

func TestTokenOfSomebodyElseCannotBeRevoked(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	alice := newOwner(t, storage, "alice")
	bob := newOwner(t, storage, "bobby")

	record, secret, err := storage.Tokens.Create(ctx, alice, "ci", "", time.Time{})
	require.NoError(t, err)

	require.ErrorIs(t, storage.Tokens.Revoke(ctx, bob, record.ID), ErrTokenNotFound)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
}

func TestInactiveOwnerStopsTheToken(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")

	_, secret, err := storage.Tokens.Create(ctx, owner, "ci", "", time.Time{})
	require.NoError(t, err)

	owner.Active = false
	err = storage.Users.Update(ctx, owner)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)
}

func TestLastUsedIsWrittenWithADebounce(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")

	record, secret, err := storage.Tokens.Create(ctx, owner, "ci", "", time.Time{})
	require.NoError(t, err)
	require.Nil(t, record.LastUsed)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)

	first := stored(t, storage, record.ID)
	require.NotNil(t, first.LastUsed)

	time.Sleep(20 * time.Millisecond)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)

	require.Equal(t, first.LastUsed.UnixNano(), stored(t, storage, record.ID).LastUsed.UnixNano(), "not written again inside the window")

	// Once the last use is old enough it is written again.
	old := time.Now().Add(-time.Hour).UTC()

	_, err = storage.handle.NewUpdate().
		Model((*model.UserToken)(nil)).
		Set("last_used_at = ?", old).
		Where("id = ?", record.ID).
		Exec(ctx)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.True(t, stored(t, storage, record.ID).LastUsed.After(old.Add(time.Minute)))
}

func stored(t *testing.T, storage *Store, id string) *model.UserToken {
	t.Helper()

	record := &model.UserToken{}
	require.NoError(t, storage.handle.NewSelect().Model(record).Where("id = ?", id).Scan(context.Background()))

	return record
}

func TestTokenNameAndScopeAreValidated(t *testing.T) {
	storage := newDemoStore(t)
	owner := newOwner(t, storage, "alice")

	_, _, err := storage.Tokens.Create(context.Background(), owner, "", "", time.Time{})
	require.Error(t, err)

	_, _, err = storage.Tokens.Create(context.Background(), owner, "ci", "admin", time.Time{})
	require.Error(t, err)
}

func TestCleanupRemovesOldRevokedAndExpiredTokens(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()
	owner := newOwner(t, storage, "alice")

	gone, _, err := storage.Tokens.Create(ctx, owner, "gone", "", time.Now().Add(-30*24*time.Hour))
	require.NoError(t, err)

	kept, _, err := storage.Tokens.Create(ctx, owner, "kept", "", time.Time{})
	require.NoError(t, err)

	require.NoError(t, storage.Tokens.CleanupAccessTokens(ctx))

	count, err := storage.handle.NewSelect().Model((*model.UserToken)(nil)).Where("id = ?", gone.ID).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	count, err = storage.handle.NewSelect().Model((*model.UserToken)(nil)).Where("id = ?", kept.ID).Count(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestServiceAccountsHaveTokensButNoLogin(t *testing.T) {
	storage := newDemoStore(t)
	ctx := context.Background()

	account, err := storage.Users.CreateServiceAccount(ctx, "deploy-bot", "Deploy bot")
	require.NoError(t, err)
	require.Equal(t, model.UserKindService, account.Kind)
	require.True(t, account.Active)
	require.Empty(t, account.Hashword)

	_, secret, err := storage.Tokens.Create(ctx, account, "ci", "", time.Time{})
	require.NoError(t, err)

	_, user, err := storage.Tokens.Authenticate(ctx, secret)
	require.NoError(t, err)
	require.Equal(t, account.ID, user.ID)

	// People and service accounts are listed apart.
	people, _, err := storage.Users.List(ctx, model.ListParams{})
	require.NoError(t, err)

	for _, person := range people {
		require.NotEqual(t, account.ID, person.ID)
	}

	accounts, total, err := storage.Users.ListServiceAccounts(ctx, model.ListParams{})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, account.ID, accounts[0].ID)

	// Deactivating ends the token at once.
	account.Active = false
	_, err = storage.Users.UpdateServiceAccount(ctx, account)
	require.NoError(t, err)

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)

	// A person is no service account.
	person := newOwner(t, storage, "carol")
	_, err = storage.Users.ShowServiceAccount(ctx, person.ID)
	require.ErrorIs(t, err, ErrServiceAccountNotFound)

	require.NoError(t, storage.Users.DeleteServiceAccount(ctx, account.ID))

	_, _, err = storage.Tokens.Authenticate(ctx, secret)
	require.ErrorIs(t, err, ErrTokenInvalid)
}
