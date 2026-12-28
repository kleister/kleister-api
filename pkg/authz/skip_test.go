package authz

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedWithoutMigrationsFailsOnAnEmptyDatastore(t *testing.T) {
	waitInterval = 5 * time.Millisecond

	t.Cleanup(func() { waitInterval = 2 * time.Second })

	_, err := New(testConfig(t), WithoutMigrations(100*time.Millisecond))

	require.Error(t, err)
	assert.ErrorContains(t, err, "database migrate")
}

func TestEmbeddedWithoutMigrationsUsesAPreparedDatastore(t *testing.T) {
	waitInterval = 5 * time.Millisecond

	t.Cleanup(func() { waitInterval = 2 * time.Second })

	cfg := testConfig(t)

	prepared, err := New(cfg)
	require.NoError(t, err)
	require.NoError(t, prepared.Close())

	checker, err := New(cfg, WithoutMigrations(time.Second))
	require.NoError(t, err)

	t.Cleanup(func() { _ = checker.Close() })

	require.NoError(t, checker.Ready(t.Context()))
}
