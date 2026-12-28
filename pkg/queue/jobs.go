package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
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

	// jobMaxDeliver is how often a failing job is tried before it is moved to
	// the dead letter queue.
	jobMaxDeliver = 5
)

var (
	// jobRetryDelay is the pause before a failed job is tried again.
	jobRetryDelay = 30 * time.Second

	// jobAckWaitFor and jobMaxDeliverFor are the limits a new worker gets,
	// tests shorten them.
	jobAckWaitFor    = jobAckWait
	jobMaxDeliverFor = jobMaxDeliver
)

// permanentError marks a failure that no retry can fix.
type permanentError struct {
	err error
}

func (p *permanentError) Error() string { return p.err.Error() }
func (p *permanentError) Unwrap() error { return p.err }

// Permanent wraps the error of a handler that retrying cannot fix, like a
// payload that does not parse. The job is moved to the dead letter queue at
// once instead of being tried again.
func Permanent(err error) error {
	if err == nil {
		return nil
	}

	return &permanentError{err: err}
}

// SetRetryDelay changes the pause before a failed job is tried again, tests
// shorten it.
func SetRetryDelay(delay time.Duration) {
	jobRetryDelay = delay
}

// Handler works one job. Returning an error hands the job back to the queue,
// so a handler has to be idempotent.
type Handler func(ctx context.Context, payload []byte) error

// durable is the durable half of a broker, a work queue on a JetStream
// stream. The embedded and the external broker both build it from their
// connection.
type durable struct {
	js jetstream.JetStream
	nc *nats.Conn

	mu   sync.RWMutex
	hook func(queue string)

	stopAdvisory func() error
}

// newDurable makes sure the stream of the job queues exists.
func newDurable(ctx context.Context, nc *nats.Conn, storage jetstream.StorageType, maxAge time.Duration) (*durable, error) {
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

	if maxAge <= 0 {
		maxAge = defaultDeadLetterMaxAge
	}

	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       deadStream,
		Subjects:   []string{deadPrefix + ">"},
		Retention:  jetstream.LimitsPolicy,
		Storage:    storage,
		MaxAge:     maxAge,
		Duplicates: min(jobDedupe, maxAge),
	}); err != nil {
		return nil, fmt.Errorf("failed to create the stream of the dead letters: %w", err)
	}

	d := &durable{js: js, nc: nc}

	if err := d.watchExhausted(); err != nil {
		return nil, err
	}

	return d, nil
}

// Enqueue stores a job durably. A job whose id was enqueued before, inside the
// last day, is dropped without an error: that is how several replicas that
// all want the same periodic job end up with one.
func (d *durable) Enqueue(ctx context.Context, name, id string, payload []byte) error {
	opts := []jetstream.PublishOpt{}

	if id != "" {
		opts = append(opts, jetstream.WithMsgID(id))
	}

	// The trace of whoever asks for the job continues in the worker.
	msg := &nats.Msg{
		Subject: jobPrefix + name,
		Data:    payload,
		Header:  nats.Header{},
	}

	carrier := map[string]string{}
	tracing.Inject(ctx, carrier)

	for key, value := range carrier {
		msg.Header.Set(key, value)
	}

	if _, err := d.js.PublishMsg(ctx, msg, opts...); err != nil {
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
		AckWait:       jobAckWaitFor,
		MaxDeliver:    jobMaxDeliverFor,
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

// work runs one job and settles the message. A job that fails for its last
// delivery, or with a permanent error, is moved to the dead letter queue.
func (d *durable) work(name string, handler Handler, msg jetstream.Msg) {
	ctx, cancel := context.WithTimeout(context.Background(), jobAckWaitFor)
	defer cancel()

	header := msg.Headers()

	ctx = tracing.Extract(ctx, func(key string) string { return header.Get(key) })

	ctx, span := tracing.Start(ctx, "job "+name, attribute.String("job.name", name))
	defer span.End()

	err := handler(ctx, msg.Data())

	tracing.Fail(span, err)

	if err == nil {
		_ = msg.Ack()

		return
	}

	slog.Error(
		"Failed to work job",
		slog.Any("error", err),
		slog.String("job", name),
	)

	attempts := uint64(1)

	if meta, merr := msg.Metadata(); merr == nil {
		attempts = meta.NumDelivered
	}

	var permanent *permanentError

	if errors.As(err, &permanent) || attempts >= uint64(jobMaxDeliverFor) {
		reason := err.Error()

		if err := d.deadLetter(ctx, name, msg.Data(), header, reason, int(attempts), ""); err != nil {
			slog.Error(
				"Failed to move job to the dead letter queue",
				slog.Any("error", err),
				slog.String("job", name),
			)

			// The delivery limit decides: the job stays in the queue and
			// the advisory of the exhausted deliveries moves it later.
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

// ready reports whether the job queues can be used.
func (d *durable) ready(ctx context.Context) error {
	if _, err := d.js.Stream(ctx, jobStream); err != nil {
		return errors.Join(errors.New("job queue is not available"), err)
	}

	return nil
}
