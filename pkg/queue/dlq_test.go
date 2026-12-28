package queue

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func newTestBroker(t *testing.T) Broker {
	t.Helper()

	SetRetryDelay(10 * time.Millisecond)
	t.Cleanup(func() { SetRetryDelay(30 * time.Second) })

	broker, err := New(config.Queue{Embedded: config.QueueEmbedded{Store: config.QueueStoreMemory}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	return broker
}

func waitDead(t *testing.T, broker Broker, want uint64) {
	t.Helper()

	require.Eventually(t, func() bool {
		count, err := broker.CountDead(context.Background())

		return err == nil && count == want
	}, 5*time.Second, 20*time.Millisecond)
}

func TestFailingJobMovesToTheDeadLettersAndCanBeRetried(t *testing.T) {
	ctx := context.Background()
	broker := newTestBroker(t)

	var (
		calls atomic.Int32
		fixed atomic.Bool
		done  = make(chan struct{}, 1)
	)

	stop, err := broker.Work(ctx, "flaky", func(_ context.Context, payload []byte) error {
		calls.Add(1)

		if !fixed.Load() {
			return errors.New("boom\nsecond line " + strings.Repeat("x", 2000))
		}

		require.Equal(t, "payload", string(payload))
		done <- struct{}{}

		return nil
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "flaky", "job-1", []byte("payload")))
	waitDead(t, broker, 1)
	require.Equal(t, int32(jobMaxDeliver), calls.Load())

	letters, next, err := broker.DeadLetters(ctx, DeadQuery{Limit: 10})
	require.NoError(t, err)
	require.Zero(t, next)
	require.Len(t, letters, 1)
	require.Equal(t, "flaky", letters[0].Queue)
	require.Equal(t, jobMaxDeliver, letters[0].Attempts)
	require.Equal(t, len("payload"), letters[0].Size)
	require.Equal(t, "failed on its last delivery attempt", letters[0].Reason)
	require.NotContains(t, letters[0].Error, "\n")
	require.LessOrEqual(t, len(letters[0].Error), maxErrorLength+3)
	require.WithinDuration(t, time.Now(), letters[0].FailedAt, time.Minute)

	// After the fix a retry works the job again and clears the letter.
	fixed.Store(true)
	require.NoError(t, broker.RetryDead(ctx, letters[0].Sequence))

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the retried job was not worked")
	}

	waitDead(t, broker, 0)
	require.ErrorIs(t, broker.RetryDead(ctx, letters[0].Sequence), ErrDeadNotFound)
}

func TestPermanentErrorSkipsTheRetries(t *testing.T) {
	ctx := context.Background()
	broker := newTestBroker(t)

	var calls atomic.Int32

	stop, err := broker.Work(ctx, "broken", func(context.Context, []byte) error {
		calls.Add(1)

		return Permanent(errors.New("payload does not parse"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "broken", "", []byte("{")))
	waitDead(t, broker, 1)
	require.Equal(t, int32(1), calls.Load())

	letters, _, err := broker.DeadLetters(ctx, DeadQuery{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, "failed permanently", letters[0].Reason)
	require.Equal(t, 1, letters[0].Attempts)

	require.True(t, IsPermanent(Permanent(errors.New("x"))))
	require.False(t, IsPermanent(errors.New("x")))
	require.NoError(t, Permanent(nil))
}

func TestDiscardIsIdempotentInItsResult(t *testing.T) {
	ctx := context.Background()
	broker := newTestBroker(t)

	stop, err := broker.Work(ctx, "broken", func(context.Context, []byte) error {
		return Permanent(errors.New("no"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "broken", "", []byte("a")))
	waitDead(t, broker, 1)

	letters, _, err := broker.DeadLetters(ctx, DeadQuery{Limit: 10})
	require.NoError(t, err)

	require.NoError(t, broker.DiscardDead(ctx, letters[0].Sequence))
	require.ErrorIs(t, broker.DiscardDead(ctx, letters[0].Sequence), ErrDeadNotFound)
	waitDead(t, broker, 0)
}

func TestDeadLettersArePaged(t *testing.T) {
	ctx := context.Background()
	broker := newTestBroker(t)

	stop, err := broker.Work(ctx, "broken", func(context.Context, []byte) error {
		return Permanent(errors.New("no"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	for _, id := range []string{"a", "b", "c"} {
		require.NoError(t, broker.Enqueue(ctx, "broken", id, []byte(id)))
	}

	waitDead(t, broker, 3)

	first, cursor, err := broker.DeadLetters(ctx, DeadQuery{Limit: 2})
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.NotZero(t, cursor)

	second, cursor, err := broker.DeadLetters(ctx, DeadQuery{Limit: 2, Cursor: cursor})
	require.NoError(t, err)
	require.Len(t, second, 1)
	require.Zero(t, cursor)
	require.Greater(t, second[0].Sequence, first[1].Sequence)
}

func TestDeadLettersPageNewestFirstAndBySkip(t *testing.T) {
	ctx := context.Background()
	broker := newTestBroker(t)

	stop, err := broker.Work(ctx, "broken", func(context.Context, []byte) error {
		return Permanent(errors.New("no"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	for _, id := range []string{"a", "b", "c", "d", "e"} {
		require.NoError(t, broker.Enqueue(ctx, "broken", id, []byte(id)))
	}

	waitDead(t, broker, 5)

	all, _, err := broker.DeadLetters(ctx, DeadQuery{Limit: 10})
	require.NoError(t, err)
	require.Len(t, all, 5)

	// Newest first walks back from the latest letter by cursor.
	first, cursor, err := broker.DeadLetters(ctx, DeadQuery{Limit: 2, NewestFirst: true})
	require.NoError(t, err)
	require.Equal(t, []uint64{all[4].Sequence, all[3].Sequence}, []uint64{first[0].Sequence, first[1].Sequence})
	require.Equal(t, all[3].Sequence, cursor)

	second, cursor, err := broker.DeadLetters(ctx, DeadQuery{Limit: 2, NewestFirst: true, Cursor: cursor})
	require.NoError(t, err)
	require.Equal(t, []uint64{all[2].Sequence, all[1].Sequence}, []uint64{second[0].Sequence, second[1].Sequence})

	last, cursor, err := broker.DeadLetters(ctx, DeadQuery{Limit: 2, NewestFirst: true, Cursor: cursor})
	require.NoError(t, err)
	require.Len(t, last, 1)
	require.Equal(t, all[0].Sequence, last[0].Sequence)
	require.Zero(t, cursor)

	// A page by offset skips letters, also over a gap of a removed one.
	require.NoError(t, broker.DiscardDead(ctx, all[1].Sequence))

	page, _, err := broker.DeadLetters(ctx, DeadQuery{Limit: 2, Skip: 1})
	require.NoError(t, err)
	require.Equal(t, []uint64{all[2].Sequence, all[3].Sequence}, []uint64{page[0].Sequence, page[1].Sequence})

	page, _, err = broker.DeadLetters(ctx, DeadQuery{Limit: 5, Skip: 3, NewestFirst: true})
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, all[0].Sequence, page[0].Sequence)
}

func TestDeadLettersOfAnEmptyQueue(t *testing.T) {
	broker := newTestBroker(t)

	for _, newest := range []bool{false, true} {
		letters, next, err := broker.DeadLetters(context.Background(), DeadQuery{Limit: 10, NewestFirst: newest})
		require.NoError(t, err)
		require.Empty(t, letters)
		require.Zero(t, next)
	}
}

func TestExhaustedDeliveriesLandInTheDeadLetters(t *testing.T) {
	ctx := context.Background()
	broker := newTestBroker(t)

	js := broker.(*embedded).js

	// A worker that dies on the job never answers, so the deliveries run out.
	consumer, err := js.CreateOrUpdateConsumer(ctx, jobStream, jetstream.ConsumerConfig{
		Durable:       "crashy",
		FilterSubject: jobPrefix + "crashy",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       300 * time.Millisecond,
		MaxDeliver:    2,
	})
	require.NoError(t, err)

	require.NoError(t, broker.Enqueue(ctx, "crashy", "", []byte("secret payload")))

	for range 2 {
		require.Eventually(t, func() bool {
			batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(time.Second))

			if err != nil {
				return false
			}

			got := 0

			for range batch.Messages() {
				got++
			}

			return got == 1
		}, 5*time.Second, 50*time.Millisecond)
	}

	// The server notices the used up deliveries when a worker asks for the
	// next job, the real workers keep asking.
	require.Eventually(t, func() bool {
		batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(200*time.Millisecond))

		if err == nil {
			for range batch.Messages() {
			}
		}

		count, err := broker.CountDead(ctx)

		return err == nil && count == 1
	}, 10*time.Second, 100*time.Millisecond)

	letters, _, err := broker.DeadLetters(ctx, DeadQuery{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, "crashy", letters[0].Queue)
	require.Equal(t, deadReasonExhausted, letters[0].Reason)
	require.Equal(t, 2, letters[0].Attempts)

	stream, err := js.Stream(ctx, jobStream)
	require.NoError(t, err)

	info, err := stream.Info(ctx)
	require.NoError(t, err)
	require.Zero(t, info.State.Msgs, "the job left the work queue")
}

func TestDeadLetterKeepsTheTraceAndTracesTheCalls(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()

	otel.SetTracerProvider(sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(recorder),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	ctx, span := otel.Tracer("test").Start(context.Background(), "request")
	traceID := span.SpanContext().TraceID().String()

	broker := newTestBroker(t)

	stop, err := broker.Work(ctx, "broken", func(context.Context, []byte) error {
		return Permanent(errors.New("no"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "broken", "", []byte("a")))
	span.End()
	waitDead(t, broker, 1)

	letters, _, err := broker.DeadLetters(context.Background(), DeadQuery{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, traceID, letters[0].TraceID)

	names := map[string]bool{}

	for _, ended := range recorder.Ended() {
		names[ended.Name()] = true

		if ended.Name() == "queue dead letter" {
			attributes := map[string]string{}

			for _, attr := range ended.Attributes() {
				attributes[string(attr.Key)] = attr.Value.String()
			}

			require.Equal(t, "broken", attributes["queue.name"])
			require.Equal(t, traceID, ended.SpanContext().TraceID().String(), "continues the trace of the enqueue")
		}
	}

	require.True(t, names["queue enqueue"])
	require.True(t, names["queue work"])
	require.True(t, names["queue dead letter"])
}

func TestCollectorCountsDeadLetters(t *testing.T) {
	ctx := context.Background()
	broker := newTestBroker(t)

	collector := NewCollector("test", broker)

	stop, err := broker.Work(ctx, "broken", func(context.Context, []byte) error {
		return Permanent(errors.New("no"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "broken", "", []byte("a")))
	waitDead(t, broker, 1)

	require.Equal(t, 2, testutil.CollectAndCount(collector))
	require.NoError(t, testutil.CollectAndCompare(collector, strings.NewReader(`
# HELP test_job_dead_letters Number of jobs in the dead letter queue.
# TYPE test_job_dead_letters gauge
test_job_dead_letters 1
# HELP test_job_dead_letters_total Total number of jobs that moved to the dead letter queue.
# TYPE test_job_dead_letters_total counter
test_job_dead_letters_total{queue="broken"} 1
`)))
}
