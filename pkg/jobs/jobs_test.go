package jobs

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func memoryBroker(t *testing.T) queue.Broker {
	t.Helper()

	broker, err := queue.New(config.Queue{
		Driver:   config.QueueDriverEmbedded,
		Embedded: config.QueueEmbedded{Store: config.QueueStoreMemory},
	})

	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	return broker
}

// Two replicas that share a queue run a periodic job once per period.
func TestReplicasRunAPeriodicJobOncePerPeriod(t *testing.T) {
	broker := memoryBroker(t)

	var runs atomic.Int32

	job := Job{
		Name:  "once",
		Every: time.Hour,
		Run: func(context.Context) error {
			runs.Add(1)

			return nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 2)

	for range 2 {
		go func() { done <- Run(ctx, broker, job) }()
	}

	require.Eventually(t, func() bool { return runs.Load() >= 1 }, 20*time.Second, 20*time.Millisecond)

	// Both replicas asked, the queue kept one job.
	time.Sleep(300 * time.Millisecond)
	assert.EqualValues(t, 1, runs.Load())

	cancel()
	require.NoError(t, <-done)
	require.NoError(t, <-done)
}

// A job that fails comes back until it works.
func TestAFailingJobIsRetried(t *testing.T) {
	broker := memoryBroker(t)

	queue.SetRetryDelay(100 * time.Millisecond)
	t.Cleanup(func() { queue.SetRetryDelay(30 * time.Second) })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var tries atomic.Int32

	stop, err := broker.Work(ctx, "retry", func(context.Context, []byte) error {
		if tries.Add(1) == 1 {
			return errors.New("first try fails")
		}

		return nil
	})

	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "retry", "once", nil))
	require.NoError(t, broker.Enqueue(ctx, "retry", "once", nil), "the same id is dropped without an error")

	require.Eventually(t, func() bool { return tries.Load() >= 2 }, 10*time.Second, 50*time.Millisecond)
	assert.EqualValues(t, 2, tries.Load())
}

func TestAJobNeedsAnInterval(t *testing.T) {
	err := Run(context.Background(), memoryBroker(t), Job{Name: "bad"})

	require.Error(t, err)
}
