package store

import (
	"context"
	"database/sql"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dexidp/dex/storage"
	"github.com/dexidp/dex/storage/conformance"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"github.com/uptrace/bun/driver/sqliteshim"
)

// fresh drops and creates the table, so every test starts with an empty one.
func fresh(t *testing.T, db *bun.DB) storage.Storage {
	t.Helper()

	require.NoError(t, DropTable(context.Background(), db))
	require.NoError(t, CreateTable(context.Background(), db))

	return New(db)
}

func sqliteDB(t *testing.T, dsn string) *bun.DB {
	t.Helper()

	sqldb, err := sql.Open(sqliteshim.ShimName, dsn)
	require.NoError(t, err)

	db := bun.NewDB(sqldb, sqlitedialect.New())
	t.Cleanup(func() { _ = db.Close() })

	return db
}

func sqliteFile(t *testing.T) *bun.DB {
	t.Helper()

	return sqliteDB(t, "file:"+filepath.Join(t.TempDir(), "dex.sqlite3")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
}

func sqliteMemory(t *testing.T) *bun.DB {
	t.Helper()

	return sqliteDB(t, fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=busy_timeout(5000)", strings.ReplaceAll(t.Name(), "/", "_")))
}

// SQLite has one writer, the nested updates of the transaction suite wait for
// each other forever there, Dex runs its own SQLite storage without it as well.
func TestConformanceOnSQLiteFile(t *testing.T) {
	db := sqliteFile(t)

	newStorage := func(t *testing.T) storage.Storage { return fresh(t, db) }

	conformance.RunTests(t, newStorage)
	conformance.RunConcurrencyTests(t, newStorage)
}

func TestConformanceOnSQLiteMemory(t *testing.T) {
	db := sqliteMemory(t)

	newStorage := func(t *testing.T) storage.Storage { return fresh(t, db) }

	conformance.RunTests(t, newStorage)
	conformance.RunConcurrencyTests(t, newStorage)
}

// A suite that a Dex update adds must be run here, so this fails until it is.
func TestEveryConformanceSuiteIsRun(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/dexidp/dex").Output()
	require.NoError(t, err)

	dir := filepath.Join(strings.TrimSpace(string(out)), "storage", "conformance")

	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	require.NoError(t, err)

	var found []string

	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}

		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		require.NoError(t, err)

		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.IsExported() && strings.HasPrefix(fn.Name.Name, "Run") {
				found = append(found, fn.Name.Name)
			}
		}
	}

	sort.Strings(found)

	// Run by TestConformanceOnSQLiteFile and TestConformanceOnTheNetworkedDatabase.
	require.Equal(t, []string{"RunConcurrencyTests", "RunTests", "RunTransactionTests"}, found)
	require.True(t, slices.IsSorted(found))
}

func TestKeysAndRefreshTokensSurviveARestart(t *testing.T) {
	ctx := context.Background()
	db := sqliteFile(t)

	require.NoError(t, CreateTable(ctx, db))

	first := New(db)

	keys := storage.Keys{NextRotation: time.Now().UTC().Add(time.Hour).Round(time.Second)}
	require.NoError(t, first.UpdateKeys(ctx, func(storage.Keys) (storage.Keys, error) { return keys, nil }))
	require.NoError(t, first.CreateRefresh(ctx, storage.RefreshToken{ID: "refresh", Token: "secret", ClientID: "web"}))
	require.NoError(t, first.Close())

	second := New(db)

	got, err := second.GetKeys(ctx)
	require.NoError(t, err)
	require.True(t, keys.NextRotation.Equal(got.NextRotation))

	token, err := second.GetRefresh(ctx, "refresh")
	require.NoError(t, err)
	require.Equal(t, "secret", token.Token)
}

func TestGarbageCollectionRemovesWhatExpired(t *testing.T) {
	ctx := context.Background()
	db := sqliteFile(t)

	require.NoError(t, CreateTable(ctx, db))

	s := New(db)
	now := time.Now().UTC()

	require.NoError(t, s.CreateAuthRequest(ctx, storage.AuthRequest{ID: "old", Expiry: now.Add(-time.Minute)}))
	require.NoError(t, s.CreateAuthRequest(ctx, storage.AuthRequest{ID: "new", Expiry: now.Add(time.Hour)}))
	require.NoError(t, s.CreateAuthCode(ctx, storage.AuthCode{ID: "code", Expiry: now.Add(-time.Minute)}))
	require.NoError(t, s.CreateDeviceRequest(ctx, storage.DeviceRequest{UserCode: "AAAA-BBBB", Expiry: now.Add(-time.Minute)}))
	require.NoError(t, s.CreateDeviceToken(ctx, storage.DeviceToken{DeviceCode: "device", Expiry: now.Add(-time.Minute)}))
	require.NoError(t, s.CreateAuthSession(ctx, storage.AuthSession{ID: "idle", AbsoluteExpiry: now.Add(time.Hour), IdleExpiry: now.Add(-time.Minute)}))
	require.NoError(t, s.CreateRefresh(ctx, storage.RefreshToken{ID: "refresh"}))

	result, err := s.GarbageCollect(ctx, now)
	require.NoError(t, err)
	require.EqualValues(t, 1, result.AuthRequests)
	require.EqualValues(t, 1, result.AuthCodes)
	require.EqualValues(t, 1, result.DeviceRequests)
	require.EqualValues(t, 1, result.DeviceTokens)
	require.EqualValues(t, 1, result.AuthSessions)

	_, err = s.GetAuthRequest(ctx, "old")
	require.ErrorIs(t, err, storage.ErrNotFound)

	_, err = s.GetAuthRequest(ctx, "new")
	require.NoError(t, err)

	_, err = s.GetRefresh(ctx, "refresh")
	require.NoError(t, err, "refresh tokens are not collected")
}

func TestIdentifiersAreUnambiguous(t *testing.T) {
	require.NotEqual(t, pair("ab", "c"), pair("a", "bc"))
	require.NotEqual(t, pair("1:a", "b"), pair("1", ":ab"))
}
