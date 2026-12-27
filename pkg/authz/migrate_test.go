package authz

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMigrateCopiesEveryTuple(t *testing.T) {
	ctx := context.Background()
	from, to := newTestChecker(t), newTestChecker(t)

	// More than one chunk, so that the chunking is covered as well.
	var tuples []TupleKey

	for i := range maxTuplesPerWrite + 20 {
		tuples = append(tuples, TupleKey{
			Subject:  fmt.Sprintf("user:u%d", i),
			Relation: "owner",
			Object:   fmt.Sprintf("%s:p%d", testType, i),
		})
	}

	require.NoError(t, from.Write(ctx, tuples...))

	count, err := Migrate(ctx, from, to)
	require.NoError(t, err)
	require.Equal(t, len(tuples), count)

	copied, err := to.ReadAll(ctx)
	require.NoError(t, err)
	require.Len(t, copied, len(tuples))

	ok, err := to.Check(ctx, "user:u7", "owner", obj(testType, "p7"))
	require.NoError(t, err)
	require.True(t, ok)

	// Running it again changes nothing.
	count, err = Migrate(ctx, from, to)
	require.NoError(t, err)
	require.Equal(t, len(tuples), count)

	copied, err = to.ReadAll(ctx)
	require.NoError(t, err)
	require.Len(t, copied, len(tuples))
}

func TestMigrateOfAnEmptyBackend(t *testing.T) {
	count, err := Migrate(context.Background(), newTestChecker(t), newTestChecker(t))
	require.NoError(t, err)
	require.Zero(t, count)
}
