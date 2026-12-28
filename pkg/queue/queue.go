package queue

//go:generate mockgen -source queue.go -destination mock.go -package queue

import (
	"context"

	"github.com/kleister/kleister-api/pkg/config"
)

// Broker defines the interface used by the rest of the app, regardless of
// whether the underlying NATS instance is embedded or external. Publish and
// Subscribe are a lightweight notification bus: a message published to a
// subject with no current subscriber is dropped, durability lives in the
// database. Enqueue and Work are the durable job queue for background work
// like cleanups: a job stays until a worker has finished it.
type Broker interface {
	// Publish fires a notification on subject. If nothing is currently
	// subscribed, the message is silently dropped.
	Publish(ctx context.Context, subject string, payload []byte) error

	// Subscribe registers handler to be called for every message published
	// on subject, returning a function to stop receiving them.
	Subscribe(ctx context.Context, subject string, handler func(payload []byte)) (unsubscribe func() error, err error)

	// Enqueue stores a job on the durable queue name, it is worked by exactly
	// one worker and survives a restart. A job whose id was enqueued within
	// the last day is dropped, an empty id never is.
	Enqueue(ctx context.Context, name, id string, payload []byte) error

	// Work calls handler for the jobs of the durable queue name until the
	// returned function stops it. A failing handler gets the job again later.
	Work(ctx context.Context, name string, handler Handler) (stop func() error, err error)

	// DeadLetters lists the jobs that failed for good, oldest first: those
	// after the cursor sequence (0 starts at the beginning), at most limit.
	// The second result is the cursor of the next page, 0 for the last one.
	DeadLetters(ctx context.Context, limit int, cursor uint64) ([]DeadLetter, uint64, error)

	// RetryDead enqueues a dead letter as a new job and removes it. A
	// sequence that is not there answers ErrDeadNotFound.
	RetryDead(ctx context.Context, seq uint64) error

	// DiscardDead removes a dead letter without working it again. A sequence
	// that is not there answers ErrDeadNotFound.
	DiscardDead(ctx context.Context, seq uint64) error

	// CountDead returns the number of dead letters.
	CountDead(ctx context.Context) (uint64, error)

	// Ready reports whether the broker is ready to serve requests.
	Ready(ctx context.Context) error

	// Close releases any resources held by the broker.
	Close() error
}

// New builds a Broker for the given config, choosing embedded or external
// mode based on cfg.Driver: nats connects to an
// external NATS server, embedded runs one in the process.
func New(cfg config.Queue) (Broker, error) {
	switch cfg.Driver {
	case "nats":
		return newExternal(cfg)
	}

	return newEmbedded(cfg)
}
