package authz

import (
	"context"
	"fmt"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"path/filepath"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func obj(kind, id string) string {
	return kind + ":" + id
}

// testConfig returns a fresh on-disk sqlite config per test. A true
// ":memory:" DSN can't be reused here since the migrate step and the
// datastore each open their own connection, and SQLite's in-memory
// databases are only shared across connections in shared-cache mode, which
// is fragile to rely on once connections are pooled/closed in between.
//
// journal_mode is forced to DELETE (rather than the WAL default) since WAL
// leaves "-wal"/"-shm" sidecar files whose final checkpoint can race with
// t.TempDir()'s cleanup, intermittently failing it with "directory not
// empty".
func testConfig(t *testing.T) config.Authz {
	t.Helper()

	return config.Authz{
		Driver:  "sqlite3",
		Name:    filepath.Join(t.TempDir(), "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	}
}

func newTestChecker(t *testing.T) Checker {
	t.Helper()

	checker, err := New(testConfig(t))
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = checker.Close()
	})

	return checker
}

func TestEmbeddedBootstrapIdempotent(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()

	first, err := New(cfg)
	require.NoError(t, err)
	defer func() { _ = first.Close() }()

	require.NoError(t, first.Write(ctx, TupleKey{
		Object:   obj(testType, "test"),
		Relation: "admin",
		Subject:  "user:alice",
	}))

	allowed, err := first.Check(ctx, "user:alice", "admin", obj(testType, "test"))
	require.NoError(t, err)
	assert.True(t, allowed)

	// Reopening against the same datastore must reuse the existing store and
	// model rather than erroring or creating a duplicate, and must still see
	// the tuple written through the first instance.
	second, err := New(cfg)
	require.NoError(t, err)
	defer func() { _ = second.Close() }()

	allowed, err = second.Check(ctx, "user:alice", "admin", obj(testType, "test"))
	require.NoError(t, err)
	assert.True(t, allowed)

	one, two := unwrap(first), unwrap(second)

	assert.Equal(t, one.storeID, two.storeID)
	assert.Equal(t, one.modelID, two.modelID, "the unchanged model is not written again")

	stores, err := two.server.ListStores(ctx, &openfgav1.ListStoresRequest{})
	require.NoError(t, err)
	assert.Len(t, stores.GetStores(), 1)

	models, err := two.server.ReadAuthorizationModels(ctx, &openfgav1.ReadAuthorizationModelsRequest{StoreId: two.storeID})
	require.NoError(t, err)
	assert.Len(t, models.GetAuthorizationModels(), 1)
}

func TestEmbeddedReady(t *testing.T) {
	require.NoError(t, newTestChecker(t).Ready(context.Background()))
}

func TestCheckWriteDelete(t *testing.T) {
	c := newTestChecker(t)
	ctx := context.Background()
	object := obj(testType, "p1")

	ok, err := c.Check(ctx, "user:alice", "admin", object)
	require.NoError(t, err)
	require.False(t, ok)

	tuple := TupleKey{Subject: "user:alice", Relation: "owner", Object: object}
	require.NoError(t, c.Write(ctx, tuple))
	require.NoError(t, c.Write(ctx, tuple), "re-writing is idempotent")

	for _, rel := range []string{"owner", "admin", "user"} {
		ok, err = c.Check(ctx, "user:alice", rel, object)
		require.NoError(t, err)
		require.True(t, ok, rel)
	}

	objects, err := c.ListObjects(ctx, "user:alice", "user", testType)
	require.NoError(t, err)
	require.Contains(t, objects, object)

	require.NoError(t, c.Delete(ctx, tuple))
	require.NoError(t, c.Delete(ctx, tuple), "re-deleting is idempotent")

	ok, err = c.Check(ctx, "user:alice", "owner", object)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestWriteAndDeleteWithoutTuples(t *testing.T) {
	c := newTestChecker(t)

	require.NoError(t, c.Write(context.Background()))
	require.NoError(t, c.Delete(context.Background()))
}

func TestHierarchyOwnerAdminUser(t *testing.T) {
	c := newTestChecker(t)
	ctx := context.Background()
	object := obj(testType, "p1")

	require.NoError(t, c.Write(ctx, TupleKey{Object: object, Relation: "owner", Subject: "user:owner"}))

	for _, relation := range []string{"owner", "admin", "user"} {
		allowed, err := c.Check(ctx, "user:owner", relation, object)
		require.NoError(t, err)
		assert.Truef(t, allowed, "owner should satisfy %s", relation)
	}

	require.NoError(t, c.Write(ctx, TupleKey{Object: object, Relation: "admin", Subject: "user:admin"}))

	allowed, err := c.Check(ctx, "user:admin", "owner", object)
	require.NoError(t, err)
	assert.False(t, allowed, "admin should not satisfy owner")

	allowed, err = c.Check(ctx, "user:admin", "user", object)
	require.NoError(t, err)
	assert.True(t, allowed, "admin should satisfy user")
}

func TestGroupMembershipGrantsAccess(t *testing.T) {
	c := newTestChecker(t)
	ctx := context.Background()
	object := obj(testType, "p1")

	require.NoError(t, c.Write(ctx,
		TupleKey{Object: "group:g1", Relation: "user", Subject: "user:bob"},
		TupleKey{Object: object, Relation: "user", Subject: "group:g1#user"},
	))

	allowed, err := c.Check(ctx, "user:bob", "user", object)
	require.NoError(t, err)
	assert.True(t, allowed)

	allowed, err = c.Check(ctx, "user:bob", "admin", object)
	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestChildInheritsFromParent(t *testing.T) {
	if testChildType == "" {
		t.Skip("the model has no child type")
	}

	c := newTestChecker(t)
	ctx := context.Background()
	child := obj(testChildType, "c1")

	require.NoError(t, c.Write(ctx,
		TupleKey{Object: obj(testType, "p1"), Relation: "admin", Subject: "user:carol"},
		TupleKey{Object: child, Relation: "parent", Subject: obj(testType, "p1")},
	))

	for _, relation := range []string{"admin", "user"} {
		allowed, err := c.Check(ctx, "user:carol", relation, child)
		require.NoError(t, err)
		assert.Truef(t, allowed, relation)
	}

	allowed, err := c.Check(ctx, "user:carol", "owner", child)
	require.NoError(t, err)
	assert.False(t, allowed)

	allowed, err = c.Check(ctx, "user:dave", "user", child)
	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestCheckOfAnInvalidRelationFailsClosed(t *testing.T) {
	allowed, err := newTestChecker(t).Check(context.Background(), "user:alice", "nonexistent", obj(testType, "p1"))

	require.Error(t, err)
	assert.False(t, allowed)
}

func TestReadReturnsDirectTuplesOnly(t *testing.T) {
	c := newTestChecker(t)
	ctx := context.Background()
	object := obj(testType, "p1")

	require.NoError(t, c.Write(ctx,
		TupleKey{Object: object, Relation: "admin", Subject: "user:alice"},
		TupleKey{Object: object, Relation: "user", Subject: "user:bob"},
	))

	tuples, err := c.Read(ctx, object, "owner", "admin", "user")
	require.NoError(t, err)
	assert.Len(t, tuples, 2)

	for _, tuple := range tuples {
		assert.False(t, tuple.CreatedAt.IsZero(), "Read reports when a tuple was written")
	}

	tuples, err = c.Read(ctx, object, "admin")
	require.NoError(t, err)
	require.Len(t, tuples, 1)
	assert.Equal(t, "user:alice", tuples[0].Subject)

	require.NoError(t, c.Delete(ctx, TupleKey{Object: object, Relation: "admin", Subject: "user:alice"}))

	tuples, err = c.Read(ctx, object, "owner", "admin", "user")
	require.NoError(t, err)
	assert.Len(t, tuples, 1)
}

func TestReadByUserReturnsObjectsAcrossType(t *testing.T) {
	c := newTestChecker(t)
	ctx := context.Background()

	require.NoError(t, c.Write(ctx,
		TupleKey{Object: obj(testType, "p1"), Relation: "admin", Subject: "user:alice"},
		TupleKey{Object: obj(testType, "p2"), Relation: "user", Subject: "user:alice"},
		TupleKey{Object: obj(testType, "p3"), Relation: "user", Subject: "user:bob"},
		TupleKey{Object: obj(testOtherType, "m1"), Relation: "user", Subject: "user:alice"},
	))

	tuples, err := c.ReadByUser(ctx, "user:alice", testType, "owner", "admin", "user")
	require.NoError(t, err)
	assert.Len(t, tuples, 2)

	tuples, err = c.ReadByUser(ctx, "user:alice", testType, "admin")
	require.NoError(t, err)
	assert.Len(t, tuples, 1)
}

func TestReadAllReturnsEveryTuple(t *testing.T) {
	c := newTestChecker(t)
	ctx := context.Background()

	tuples := []TupleKey{
		{Object: obj(testType, "p1"), Relation: "admin", Subject: "user:alice"},
		{Object: obj(testOtherType, "m1"), Relation: "user", Subject: "user:bob"},
		{Object: "group:g1", Relation: "user", Subject: "user:carol"},
	}

	if testChildType != "" {
		tuples = append(tuples, TupleKey{Object: obj(testChildType, "c1"), Relation: "parent", Subject: obj(testType, "p1")})
	}

	require.NoError(t, c.Write(ctx, tuples...))

	all, err := c.ReadAll(ctx)
	require.NoError(t, err)
	assert.Len(t, all, len(tuples))
}

func TestWriteAndReadBeyondTheRequestLimits(t *testing.T) {
	c := newTestChecker(t)
	ctx := context.Background()

	// More tuples than fit into one write request and into one page of a
	// read, and a few of them twice in the same call.
	var tuples []TupleKey

	for i := range 3*maxTuplesPerWrite + 20 {
		tuples = append(tuples, TupleKey{
			Subject:  fmt.Sprintf("user:u%d", i),
			Relation: "user",
			Object:   obj(testType, "p1"),
		})
	}

	count := len(tuples)

	require.NoError(t, c.Write(ctx, append(tuples, tuples[0], tuples[count-1])...))

	all, err := c.ReadAll(ctx)
	require.NoError(t, err)
	require.Len(t, all, count)

	byObject, err := c.Read(ctx, obj(testType, "p1"), "user")
	require.NoError(t, err)
	require.Len(t, byObject, count)

	require.NoError(t, c.Delete(ctx, append(tuples, tuples[1])...))

	all, err = c.ReadAll(ctx)
	require.NoError(t, err)
	require.Empty(t, all)
}

func TestReadAllKeepsTheOrderOfTheStore(t *testing.T) {
	c := newTestChecker(t)
	ctx := context.Background()

	require.NoError(t, c.Write(ctx,
		TupleKey{Object: obj(testType, "p1"), Relation: "user", Subject: "user:a"},
		TupleKey{Object: obj(testType, "p1"), Relation: "owner", Subject: "user:b"},
		TupleKey{Object: obj(testType, "p1"), Relation: "admin", Subject: "user:c"},
	))

	first, err := c.ReadAll(ctx)
	require.NoError(t, err)

	for range 5 {
		again, err := c.ReadAll(ctx)
		require.NoError(t, err)
		require.Equal(t, first, again, "the order is stable between reads")
	}
}

func TestReadAllRoundTripsIntoAnotherBackend(t *testing.T) {
	source := newTestChecker(t)
	destination := newTestChecker(t)
	ctx := context.Background()

	require.NoError(t, source.Write(ctx,
		TupleKey{Object: obj(testType, "p1"), Relation: "admin", Subject: "user:alice"},
		TupleKey{Object: "group:g1", Relation: "user", Subject: "user:bob"},
	))

	tuples, err := source.ReadAll(ctx)
	require.NoError(t, err)
	require.NoError(t, destination.Write(ctx, tuples...))

	allowed, err := destination.Check(ctx, "user:alice", "admin", obj(testType, "p1"))
	require.NoError(t, err)
	assert.True(t, allowed)

	copied, err := destination.ReadAll(ctx)
	require.NoError(t, err)
	assert.Len(t, copied, 2)
}

func TestEmbeddedModelChangeWritesANewVersion(t *testing.T) {
	cfg := testConfig(t)

	first, err := New(cfg)
	require.NoError(t, err)

	one := unwrap(first)
	ctx := context.Background()

	// An older, different model as the latest one is replaced by the
	// compiled model on the next start, instead of being used.
	_, err = one.server.WriteAuthorizationModel(ctx, &openfgav1.WriteAuthorizationModelRequest{
		StoreId:       one.storeID,
		SchemaVersion: "1.1",
		TypeDefinitions: []*openfgav1.TypeDefinition{
			{Type: "user"},
		},
	})
	require.NoError(t, err)
	require.NoError(t, first.Close())

	second, err := New(cfg)
	require.NoError(t, err)

	t.Cleanup(func() { _ = second.Close() })

	assert.NotEqual(t, one.modelID, unwrap(second).modelID, "the model of this start is a new version")

	models, err := unwrap(second).server.ReadAuthorizationModels(ctx, &openfgav1.ReadAuthorizationModelsRequest{StoreId: one.storeID})
	require.NoError(t, err)
	assert.Len(t, models.GetAuthorizationModels(), 3)
}

// unwrap returns the embedded engine behind the tracing wrapper of New.
func unwrap(checker Checker) *embedded {
	return checker.(traced).Checker.(*embedded)
}

// A check is a span of the request, with the relation and the type of the
// object but without the ids.
func TestChecksAreSpansWithoutIds(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()

	otel.SetTracerProvider(sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(recorder),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	checker := newTestChecker(t)

	// Whether the relation exists in the model of the project does not matter,
	// the call is a span either way.
	_, _ = checker.Check(context.Background(), "user:alice-secret-id", "member", "group:group-secret-id")

	var found bool

	for _, span := range recorder.Ended() {
		if span.Name() != "authz check" {
			continue
		}

		found = true

		for _, attr := range span.Attributes() {
			assert.NotContains(t, attr.Value.String(), "secret-id")
		}
	}

	assert.True(t, found, "the check is a span")
}

func TestOpenWithoutMigrationNeedsAMigratedDatastore(t *testing.T) {
	cfg := config.Authz{
		Driver:  "sqlite3",
		Name:    filepath.Join(t.TempDir(), "authz.sqlite3"),
		Options: map[string]string{"_pragma": "journal_mode(DELETE)"},
	}

	wait, poll := datastoreWait, datastorePoll
	datastoreWait, datastorePoll = 300*time.Millisecond, 50*time.Millisecond

	t.Cleanup(func() { datastoreWait, datastorePoll = wait, poll })

	_, err := Open(cfg, false)
	require.Error(t, err)
	assert.ErrorContains(t, err, "database migrate")

	// The migrate command migrates and bootstraps, a server then starts.
	checker, err := Open(cfg, true)
	require.NoError(t, err)
	require.NoError(t, checker.Close())

	checker, err = Open(cfg, false)
	require.NoError(t, err)
	require.NoError(t, checker.Close())
}
