package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/upload"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func newDemoStore(t *testing.T) *Store {
	t.Helper()

	dir := t.TempDir()

	checker, err := authz.New(config.Authz{
		Driver:  "sqlite3",
		Name:    filepath.Join(dir, "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = checker.Close() })

	uploads, err := upload.NewFileUpload(config.Upload{Path: filepath.Join(dir, "uploads"), Perms: "0755"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = uploads.Close() })

	storage, err := NewStore(
		config.Database{
			Driver:  "sqlite3",
			Name:    filepath.Join(dir, "kleister.sqlite3"),
			Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
		},
		config.Scim{},
		config.Encrypt{Passphrase: "0123456789abcdef0123456789abcdef"},
		uploads,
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

func TestDemo(t *testing.T) {
	ctx := context.Background()
	storage := newDemoStore(t)

	require.NoError(t, storage.Admin("admin", "admin@localhost"))

	admin, err := storage.Users.Show(ctx, "admin")
	require.NoError(t, err)

	require.NoError(t, storage.Demo(ctx, admin))
	require.ErrorIs(t, storage.Demo(ctx, admin), ErrDemoExists)

	storage = storage.WithPrincipal(admin)

	users, _, err := storage.Users.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.Len(t, users, 1+len(demoUsers))

	groups, _, err := storage.Groups.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.Len(t, groups, len(demoGroups))

	members, _, err := storage.Groups.ListUsers(ctx, model.UserGroupParams{GroupID: groups[0].ID})
	require.NoError(t, err)
	require.NotEmpty(t, members)

	mods, _, err := storage.Mods.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.Len(t, mods, len(demoMods))

	packs, _, err := storage.Packs.List(ctx, model.ListParams{})
	require.NoError(t, err)
	require.Len(t, packs, len(demoPacks))
}

func TestReadingAssignmentsFailsUndecidableWhenTheBackendFails(t *testing.T) {
	checker := authz.NewMockChecker(gomock.NewController(t))
	checker.EXPECT().Read(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("down"))
	checker.EXPECT().ReadByUser(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("down"))

	_, err := authzDirectAssignments(context.Background(), checker, "pack:one")
	require.ErrorIs(t, err, authz.ErrUndecidable)

	_, err = authzUserAssignments(context.Background(), checker, "pack", "one")
	require.ErrorIs(t, err, authz.ErrUndecidable)
}
