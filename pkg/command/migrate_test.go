package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeMigrator struct {
	migrated int
	pending  []int
	calls    int
	err      error
}

func (f *fakeMigrator) Migrate(context.Context) error {
	f.migrated++

	return f.err
}

func (f *fakeMigrator) Pending(context.Context) (int, error) {
	i := f.calls
	f.calls++

	if i >= len(f.pending) {
		i = len(f.pending) - 1
	}

	return f.pending[i], nil
}

func TestPrepareSchemaApplies(t *testing.T) {
	m := &fakeMigrator{}

	require.NoError(t, prepareSchema(context.Background(), m, true, time.Second, time.Millisecond))
	assert.Equal(t, 1, m.migrated)
	assert.Zero(t, m.calls, "applying does not look at the pending migrations")
}

func TestPrepareSchemaOffWithCurrentSchema(t *testing.T) {
	m := &fakeMigrator{pending: []int{0}}

	require.NoError(t, prepareSchema(context.Background(), m, false, time.Second, time.Millisecond))
	assert.Zero(t, m.migrated, "the schema is never written")
}

func TestPrepareSchemaOffWaitsForTheJob(t *testing.T) {
	m := &fakeMigrator{pending: []int{3, 3, 1, 0}}

	require.NoError(t, prepareSchema(context.Background(), m, false, 5*time.Second, time.Millisecond))
	assert.Zero(t, m.migrated)
	assert.Equal(t, 4, m.calls)
}

func TestPrepareSchemaOffGivesUp(t *testing.T) {
	m := &fakeMigrator{pending: []int{2}}

	err := prepareSchema(context.Background(), m, false, 30*time.Millisecond, 5*time.Millisecond)

	require.Error(t, err)
	assert.ErrorContains(t, err, "2 pending migrations")
	assert.ErrorContains(t, err, "kleister-api database migrate")
	assert.Zero(t, m.migrated)
}

func TestPrepareSchemaApplyFails(t *testing.T) {
	m := &fakeMigrator{err: errors.New("boom")}

	err := prepareSchema(context.Background(), m, true, 50*time.Millisecond, time.Millisecond)

	require.ErrorContains(t, err, "failed to migrate database")
}
