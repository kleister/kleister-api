package queue

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/tracing"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// quick makes the retries of a test fast and gives every job two tries.
func quick(t *testing.T) {
	t.Helper()

	retry, ackWait, deliver := jobRetryDelay, jobAckWaitFor, jobMaxDeliverFor

	jobRetryDelay = 20 * time.Millisecond
	jobAckWaitFor = 400 * time.Millisecond
	jobMaxDeliverFor = 2

	t.Cleanup(func() {
		jobRetryDelay, jobAckWaitFor, jobMaxDeliverFor = retry, ackWait, deliver
	})
}

func memoryBroker(t *testing.T, maxAge time.Duration) *embedded {
	t.Helper()

	broker, err := New(config.Queue{
		Driver:    config.QueueDriverEmbedded,
		Embedded:  config.QueueEmbedded{Store: config.QueueStoreMemory},
		DLQMaxAge: maxAge,
	})

	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	return broker.(*embedded)
}

func waitDead(t *testing.T, broker Broker, count int64) {
	t.Helper()

	require.Eventually(t, func() bool {
		n, err := broker.CountDead(context.Background())

		return err == nil && n == count
	}, 10*time.Second, 20*time.Millisecond)
}

func TestFailingJobEndsInTheDeadLetterQueue(t *testing.T) {
	quick(t)

	broker := memoryBroker(t, 0)
	ctx := context.Background()

	var dead atomic.Value

	broker.OnDeadLetter(func(queue string) { dead.Store(queue) })

	var tries atomic.Int32

	stop, err := broker.Work(ctx, "failing", func(context.Context, []byte) error {
		tries.Add(1)

		return errors.New("boom\nsecond line " + strings.Repeat("x", 2000))
	})
	require.NoError(t, err)

	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "failing", "job-1", []byte("payload")))
	waitDead(t, broker, 1)

	require.Equal(t, int32(2), tries.Load())
	require.Equal(t, "failing", dead.Load())

	letters, next, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 10, Cursor: 0})
	require.NoError(t, err)
	require.Zero(t, next)
	require.Len(t, letters, 1)

	letter := letters[0]
	require.Equal(t, "failing", letter.Queue)
	require.Equal(t, 2, letter.Attempts)
	require.Equal(t, "job-1", letter.MessageID)
	require.Equal(t, len("payload"), letter.Size)
	require.WithinDuration(t, time.Now(), letter.FailedAt, time.Minute)
	require.LessOrEqual(t, len(letter.Error), maxErrorLength)
	require.NotContains(t, letter.Error, "\n")
	require.True(t, strings.HasPrefix(letter.Error, "boom second line"))
}

func TestPermanentErrorSkipsTheRetries(t *testing.T) {
	quick(t)

	broker := memoryBroker(t, 0)
	ctx := context.Background()

	var tries atomic.Int32

	stop, err := broker.Work(ctx, "permanent", func(context.Context, []byte) error {
		tries.Add(1)

		return Permanent(errors.New("payload does not parse"))
	})
	require.NoError(t, err)

	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "permanent", "", []byte("{")))
	waitDead(t, broker, 1)

	require.Equal(t, int32(1), tries.Load())
	require.NoError(t, Permanent(nil))
}

func TestRetryAfterTheFix(t *testing.T) {
	quick(t)

	broker := memoryBroker(t, 0)
	ctx := context.Background()

	var fixed atomic.Bool

	worked := make(chan string, 4)

	stop, err := broker.Work(ctx, "fixable", func(_ context.Context, payload []byte) error {
		if !fixed.Load() {
			return Permanent(errors.New("not yet"))
		}

		worked <- string(payload)

		return nil
	})
	require.NoError(t, err)

	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "fixable", "job", []byte("data")))
	waitDead(t, broker, 1)

	letters, _, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 10, Cursor: 0})
	require.NoError(t, err)

	fixed.Store(true)

	require.NoError(t, broker.RetryDead(ctx, letters[0].Sequence))

	select {
	case payload := <-worked:
		require.Equal(t, "data", payload)
	case <-time.After(10 * time.Second):
		t.Fatal("the retried job was not worked")
	}

	waitDead(t, broker, 0)

	// The entry is gone, a second retry has nothing to do twice.
	require.ErrorIs(t, broker.RetryDead(ctx, letters[0].Sequence), ErrDeadLetterNotFound)
	require.Empty(t, worked)
}

func TestDiscardIsFinal(t *testing.T) {
	quick(t)

	broker := memoryBroker(t, 0)
	ctx := context.Background()

	require.NoError(t, broker.deadLetter(ctx, "gone", []byte("x"), nil, "failed", 5, ""))
	waitDead(t, broker, 1)

	letters, _, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 10, Cursor: 0})
	require.NoError(t, err)

	require.NoError(t, broker.DiscardDead(ctx, letters[0].Sequence))
	waitDead(t, broker, 0)
	require.ErrorIs(t, broker.DiscardDead(ctx, letters[0].Sequence), ErrDeadLetterNotFound)
}

func TestDeadLettersArePaged(t *testing.T) {
	broker := memoryBroker(t, 0)
	ctx := context.Background()

	for range 5 {
		require.NoError(t, broker.deadLetter(ctx, "paged", []byte("x"), nil, "failed", 1, ""))
	}

	first, next, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 2, Cursor: 0})
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.Equal(t, first[1].Sequence, next)

	second, next, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 2, Cursor: next})
	require.NoError(t, err)
	require.Len(t, second, 2)
	require.Greater(t, second[0].Sequence, first[1].Sequence)

	last, next, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 2, Cursor: next})
	require.NoError(t, err)
	require.Len(t, last, 1)
	require.Zero(t, next)
}

func TestDeadLettersPageNewestFirstAndSkipRemovedEntries(t *testing.T) {
	broker := memoryBroker(t, time.Hour)
	ctx := context.Background()

	for range 7 {
		require.NoError(t, broker.deadLetter(ctx, "paged", []byte("x"), nil, "failed", 1, ""))
	}

	all, _, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 10})
	require.NoError(t, err)
	require.Len(t, all, 7)

	// Entries that were retried or discarded leave gaps in the sequence.
	require.NoError(t, broker.DiscardDead(ctx, all[5].Sequence))
	require.NoError(t, broker.DiscardDead(ctx, all[3].Sequence))

	var (
		seen   []uint64
		cursor uint64
		pages  int
	)

	for {
		page, next, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 2, Cursor: cursor, Descending: true})
		require.NoError(t, err)

		for _, letter := range page {
			seen = append(seen, letter.Sequence)
		}

		pages++

		if next == 0 {
			break
		}

		require.Equal(t, page[len(page)-1].Sequence, next)

		cursor = next
	}

	require.Equal(t, 3, pages)
	require.Equal(t, []uint64{
		all[6].Sequence, all[4].Sequence, all[2].Sequence, all[1].Sequence, all[0].Sequence,
	}, seen)

	skipped, _, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 2, Skip: 2, Descending: true})
	require.NoError(t, err)
	require.Equal(t, []uint64{all[2].Sequence, all[1].Sequence}, []uint64{skipped[0].Sequence, skipped[1].Sequence})

	ascending, next, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 2, Skip: 3})
	require.NoError(t, err)
	require.Equal(t, []uint64{all[4].Sequence, all[6].Sequence}, []uint64{ascending[0].Sequence, ascending[1].Sequence})
	require.Zero(t, next)

	empty, next, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 2, Cursor: all[0].Sequence, Descending: true})
	require.NoError(t, err)
	require.Empty(t, empty)
	require.Zero(t, next)
}

func TestDeadLettersOfAnEmptyQueue(t *testing.T) {
	broker := memoryBroker(t, time.Hour)

	for _, descending := range []bool{false, true} {
		letters, next, err := broker.DeadLetters(context.Background(), DeadLetterQuery{Descending: descending})
		require.NoError(t, err)
		require.Empty(t, letters)
		require.Zero(t, next)
	}
}

func TestMaxAgeComesFromTheConfiguration(t *testing.T) {
	broker := memoryBroker(t, 48*time.Hour)

	stream, err := broker.js.Stream(context.Background(), deadStream)
	require.NoError(t, err)

	info, err := stream.Info(context.Background())
	require.NoError(t, err)
	require.Equal(t, 48*time.Hour, info.Config.MaxAge)
	require.Equal(t, jetstream.LimitsPolicy, info.Config.Retention)

	// Without a value the default of 30 days applies.
	other := memoryBroker(t, 0)

	stream, err = other.js.Stream(context.Background(), deadStream)
	require.NoError(t, err)

	info, err = stream.Info(context.Background())
	require.NoError(t, err)
	require.Equal(t, 720*time.Hour, info.Config.MaxAge)
}

// A worker that never answers, like a crashed process, runs out of deliveries
// and its job is moved by the advisory.
func TestExhaustedDeliveriesLandInTheDeadLetterQueue(t *testing.T) {
	broker := memoryBroker(t, 0)
	ctx := context.Background()

	consumer, err := broker.js.CreateOrUpdateConsumer(ctx, jobStream, jetstream.ConsumerConfig{
		Durable:       "crashing",
		FilterSubject: jobPrefix + "crashing",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       200 * time.Millisecond,
		MaxDeliver:    2,
	})
	require.NoError(t, err)

	var seen atomic.Int32

	cc, err := consumer.Consume(func(jetstream.Msg) { seen.Add(1) })
	require.NoError(t, err)

	t.Cleanup(cc.Stop)

	require.NoError(t, broker.Enqueue(ctx, "crashing", "crash-1", []byte("payload")))
	waitDead(t, broker, 1)

	letters, _, err := broker.DeadLetters(ctx, DeadLetterQuery{Limit: 10, Cursor: 0})
	require.NoError(t, err)
	require.Len(t, letters, 1)
	require.Equal(t, "crashing", letters[0].Queue)
	require.Equal(t, "crash-1", letters[0].MessageID)
	require.Equal(t, reasonExhausted, letters[0].Error)
	require.Equal(t, int32(2), seen.Load())

	// The job left its queue.
	stream, err := broker.js.Stream(ctx, jobStream)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		info, err := stream.Info(ctx)

		return err == nil && info.State.Msgs == 0
	}, 5*time.Second, 20*time.Millisecond)
}

func TestDeadLetterCarriesTheTraceAndAShowsUpInTheTrace(t *testing.T) {
	quick(t)

	_, err := tracing.Setup(context.Background(), config.Tracing{SampleRatio: 1}, "test", "0.0.0")
	require.NoError(t, err)

	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(recorder),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	))

	broker := memoryBroker(t, 0)

	ctx, span := tracing.Start(context.Background(), "origin")
	trace := tracing.TraceID(ctx)

	stop, err := broker.Work(ctx, "traced", func(context.Context, []byte) error {
		return Permanent(errors.New("nope"))
	})
	require.NoError(t, err)

	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "traced", "", []byte("x")))
	span.End()
	waitDead(t, broker, 1)

	letters, _, err := broker.DeadLetters(context.Background(), DeadLetterQuery{Limit: 10, Cursor: 0})
	require.NoError(t, err)
	require.Equal(t, trace, letters[0].TraceID)

	found := false

	for _, s := range recorder.Ended() {
		if s.Name() != "job dead letter" {
			continue
		}

		found = true

		attributes := map[string]any{}

		for _, a := range s.Attributes() {
			attributes[string(a.Key)] = a.Value.AsInterface()
		}

		require.Equal(t, "traced", attributes["job.name"])
		require.EqualValues(t, 1, attributes["job.attempts"])
	}

	require.True(t, found, "the move shows up as a span")
}

func TestMetricsCountTheDeadLetters(t *testing.T) {
	broker := memoryBroker(t, 0)
	ctx := context.Background()

	registry := prometheus.NewRegistry()
	registry.MustRegister(NewDeadLetterMetrics("kleister_test", broker))

	require.NoError(t, broker.deadLetter(ctx, "counted", []byte("x"), nil, "failed", 5, ""))
	waitDead(t, broker, 1)

	families, err := registry.Gather()
	require.NoError(t, err)

	values := map[string]float64{}

	for _, family := range families {
		for _, metric := range family.GetMetric() {
			if family.GetType() == dto.MetricType_GAUGE {
				values[family.GetName()] = metric.GetGauge().GetValue()
			} else {
				values[family.GetName()+"/"+metric.GetLabel()[0].GetValue()] = metric.GetCounter().GetValue()
			}
		}
	}

	require.Equal(t, 1.0, values["kleister_test_job_dead_letters"])
	require.Equal(t, 1.0, values["kleister_test_job_dead_letters_total/counted"])
}

func TestErrorTextOfADeadLetterLosesCredentials(t *testing.T) {
	text := shorten("boom with token=hunter2 and klt_pat_abcdef123456 inside password=hunter3\nsecond line")

	require.NotContains(t, text, "hunter2")
	require.NotContains(t, text, "hunter3")
	require.NotContains(t, text, "klt_pat_abcdef123456")
	require.Contains(t, text, "boom")
	require.NotContains(t, text, "\n")
}
