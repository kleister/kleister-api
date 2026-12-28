package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/kleister/kleister-api/pkg/tracing"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/attribute"
)

const (
	// jobStream is the JetStream stream that holds every job queue.
	jobStream = "JOBS"

	// jobPrefix is the subject prefix of the job queues, the queue "cleanup"
	// lives on jobs.cleanup.
	jobPrefix = "jobs."

	// jobDedupe is how long a job id is remembered after it was enqueued, a
	// job with the same id inside the window is dropped. It has to be longer
	// than the interval of any periodic job, see Enqueue.
	jobDedupe = 24 * time.Hour

	// jobAckWait is how long a worker may take for one job before the job is
	// handed to another worker.
	jobAckWait = 2 * time.Minute

	// jobMaxDeliver is how often a failing job is tried before it moves to the
	// dead letter queue.
	jobMaxDeliver = 5
)

// jobRetryDelay is the pause before a failed job is tried again.
var jobRetryDelay = 30 * time.Second

// SetRetryDelay changes the pause before a failed job is tried again, tests
// shorten it.
func SetRetryDelay(delay time.Duration) {
	jobRetryDelay = delay
}

// Handler works one job. Returning an error hands the job back to the queue,
// so a handler has to be idempotent. An error that is wrapped by Permanent
// is not tried again, the job moves to the dead letter queue at once.
type Handler func(ctx context.Context, payload []byte) error

// permanent marks an error that no further delivery can fix.
type permanent struct {
	err error
}

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

// Permanent wraps the error of a handler for a job that can never succeed,
// like a payload that does not parse. The job is not retried, it moves to the
// dead letter queue.
func Permanent(err error) error {
	if err == nil {
		return nil
	}

	return permanent{err: err}
}

// IsPermanent tells whether the error was wrapped by Permanent.
func IsPermanent(err error) bool {
	var target permanent

	return errors.As(err, &target)
}

// durable is the durable half of a broker, a work queue on a JetStream
// stream and the dead letter stream beside it. The embedded and the external
// broker both build it from their connection.
type durable struct {
	js       jetstream.JetStream
	advisory *nats.Subscription
}

// newDurable makes sure the streams of the job queues and of the dead
// letters exist and watches for jobs that ran out of deliveries.
func newDurable(ctx context.Context, nc *nats.Conn, storage jetstream.StorageType, dlqMaxAge time.Duration) (*durable, error) {
	js, err := jetstream.New(nc)

	if err != nil {
		return nil, fmt.Errorf("failed to open the job queue: %w", err)
	}

	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       jobStream,
		Subjects:   []string{jobPrefix + ">"},
		Retention:  jetstream.WorkQueuePolicy,
		Storage:    storage,
		Duplicates: jobDedupe,
	}); err != nil {
		return nil, fmt.Errorf("failed to create the stream of the job queues: %w", err)
	}

	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       dlqStream,
		Subjects:   []string{dlqPrefix + ">"},
		Retention:  jetstream.LimitsPolicy,
		Storage:    storage,
		MaxAge:     dlqMaxAge,
		Duplicates: jobDedupe,
	}); err != nil {
		return nil, fmt.Errorf("failed to create the stream of the dead letters: %w", err)
	}

	d := &durable{js: js}

	// A job whose worker died on it never reports an error, the server tells
	// when the deliveries are used up.
	d.advisory, err = nc.Subscribe(advisorySubject, d.exhausted)

	if err != nil {
		return nil, fmt.Errorf("failed to watch the jobs that ran out of deliveries: %w", err)
	}

	return d, nil
}

// close stops the watch for exhausted jobs.
func (d *durable) close() {
	if d.advisory != nil {
		_ = d.advisory.Unsubscribe()
	}
}

// Enqueue stores a job durably. A job whose id was enqueued before, inside the
// last day, is dropped without an error: that is how several replicas that
// all want the same periodic job end up with one.
func (d *durable) Enqueue(ctx context.Context, name, id string, payload []byte) error {
	ctx, span := tracing.Start(
		ctx,
		"queue enqueue",
		attribute.String("queue.name", name),
	)
	defer span.End()

	msg := nats.NewMsg(jobPrefix + name)
	msg.Data = payload

	carrier := map[string]string{}
	tracing.Inject(ctx, carrier)

	for key, value := range carrier {
		msg.Header.Set(key, value)
	}

	opts := []jetstream.PublishOpt{}

	if id != "" {
		opts = append(opts, jetstream.WithMsgID(id))
	}

	if _, err := d.js.PublishMsg(ctx, msg, opts...); err != nil {
		tracing.Fail(span, err)

		return fmt.Errorf("failed to enqueue job %s: %w", name, err)
	}

	return nil
}

// Work runs handler for the jobs of the queue until stop is called. Several
// workers of one queue, in this process or another one, share its jobs.
func (d *durable) Work(ctx context.Context, name string, handler Handler) (func() error, error) {
	consumer, err := d.js.CreateOrUpdateConsumer(ctx, jobStream, jetstream.ConsumerConfig{
		Durable:       name,
		FilterSubject: jobPrefix + name,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       jobAckWait,
		MaxDeliver:    jobMaxDeliver,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to create the worker of job %s: %w", name, err)
	}

	cc, err := consumer.Consume(func(msg jetstream.Msg) {
		d.work(name, handler, msg)
	})

	if err != nil {
		return nil, fmt.Errorf("failed to start the worker of job %s: %w", name, err)
	}

	return func() error {
		cc.Stop()

		return nil
	}, nil
}

// work runs one job and settles the message. A job that fails on its last
// delivery, or for a reason no delivery can fix, moves to the dead letter queue.
func (d *durable) work(name string, handler Handler, msg jetstream.Msg) {
	base := tracing.Extract(context.Background(), msg.Headers().Get)

	ctx, cancel := context.WithTimeout(base, jobAckWait)
	defer cancel()

	attempts := uint64(1)

	if meta, err := msg.Metadata(); err == nil {
		attempts = meta.NumDelivered
	}

	ctx, span := tracing.Start(
		ctx,
		"queue work",
		attribute.String("queue.name", name),
		attribute.Int64("queue.attempt", int64(attempts)),
	)
	defer span.End()

	err := handler(ctx, msg.Data())

	if err == nil {
		_ = msg.Ack()

		return
	}

	tracing.Fail(span, err)

	slog.Error(
		"Failed to work job",
		slog.String("error", oneLine(err.Error())),
		slog.String("job", name),
		slog.String("trace_id", tracing.TraceID(ctx)),
	)

	if IsPermanent(err) || attempts >= jobMaxDeliver {
		reason := "failed on its last delivery attempt"

		if IsPermanent(err) {
			reason = "failed permanently"
		}

		if derr := d.deadLetter(ctx, name, msg, err.Error(), reason, attempts); derr != nil {
			// Keep the job where it is, it is tried again or the
			// advisory of the exhausted deliveries moves it.
			slog.Error(
				"Failed to move job to the dead letter queue",
				slog.Any("error", derr),
				slog.String("job", name),
			)

			_ = msg.NakWithDelay(jobRetryDelay)

			return
		}

		slog.Error(
			"Moved job to the dead letter queue",
			slog.String("job", name),
			slog.Uint64("tries", attempts),
		)

		_ = msg.Term()

		return
	}

	_ = msg.NakWithDelay(jobRetryDelay)
}

// exhausted moves a job whose deliveries ran out without a result.
func (d *durable) exhausted(m *nats.Msg) {
	event := struct {
		Stream     string `json:"stream"`
		StreamSeq  uint64 `json:"stream_seq"`
		Deliveries uint64 `json:"deliveries"`
	}{}

	if err := json.Unmarshal(m.Data, &event); err != nil || event.Stream != jobStream {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	stream, err := d.js.Stream(ctx, jobStream)

	if err != nil {
		return
	}

	raw, err := stream.GetMsg(ctx, event.StreamSeq)

	if err != nil {
		// Already settled, by another replica for example.
		return
	}

	name := strings.TrimPrefix(raw.Subject, jobPrefix)

	if err := d.publishDead(ctx, name, raw.Data, raw.Header, "", deadReasonExhausted, event.Deliveries, event.StreamSeq); err != nil {
		slog.Error(
			"Failed to move exhausted job to the dead letter queue",
			slog.Any("error", err),
			slog.String("job", name),
		)

		return
	}

	_ = stream.DeleteMsg(ctx, event.StreamSeq)
}

// ready reports whether the job queues can be used.
func (d *durable) ready(ctx context.Context) error {
	if _, err := d.js.Stream(ctx, jobStream); err != nil {
		return errors.Join(errors.New("job queue is not available"), err)
	}

	return nil
}
