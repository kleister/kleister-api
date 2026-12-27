package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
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

	// jobMaxDeliver is how often a failing job is tried before it is dropped.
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
// so a handler has to be idempotent.
type Handler func(ctx context.Context, payload []byte) error

// durable is the durable half of a broker, a work queue on a JetStream
// stream. The embedded and the external broker both build it from their
// connection.
type durable struct {
	js jetstream.JetStream
}

// newDurable makes sure the stream of the job queues exists.
func newDurable(ctx context.Context, nc *nats.Conn, storage jetstream.StorageType) (*durable, error) {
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

	return &durable{js: js}, nil
}

// Enqueue stores a job durably. A job whose id was enqueued before, inside the
// last day, is dropped without an error: that is how several replicas that
// all want the same periodic job end up with one.
func (d *durable) Enqueue(ctx context.Context, name, id string, payload []byte) error {
	opts := []jetstream.PublishOpt{}

	if id != "" {
		opts = append(opts, jetstream.WithMsgID(id))
	}

	if _, err := d.js.Publish(ctx, jobPrefix+name, payload, opts...); err != nil {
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
		work(name, handler, msg)
	})

	if err != nil {
		return nil, fmt.Errorf("failed to start the worker of job %s: %w", name, err)
	}

	return func() error {
		cc.Stop()

		return nil
	}, nil
}

// work runs one job and settles the message.
func work(name string, handler Handler, msg jetstream.Msg) {
	ctx, cancel := context.WithTimeout(context.Background(), jobAckWait)
	defer cancel()

	err := handler(ctx, msg.Data())

	if err == nil {
		_ = msg.Ack()

		return
	}

	slog.Error(
		"Failed to work job",
		slog.Any("error", err),
		slog.String("job", name),
	)

	if meta, merr := msg.Metadata(); merr == nil && meta.NumDelivered >= jobMaxDeliver {
		slog.Error(
			"Dropped job after too many tries",
			slog.String("job", name),
			slog.Uint64("tries", meta.NumDelivered),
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
