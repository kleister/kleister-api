package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// embedded implements Broker by running an in-process NATS server with no
// network listener at all, connected to via an in-memory pipe.
type embedded struct {
	*durable

	srv *server.Server
	nc  *nats.Conn
}

func newEmbedded(cfg config.Queue) (Broker, error) {
	storage := jetstream.FileStorage
	dir := cfg.Embedded.Path

	if cfg.Embedded.Store == config.QueueStoreMemory || dir == "" {
		storage = jetstream.MemoryStorage
		dir = ""
	}

	srv, err := server.NewServer(&server.Options{
		DontListen: true,
		JetStream:  true,
		StoreDir:   dir,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to create embedded queue server: %w", err)
	}

	go srv.Start()

	if !srv.ReadyForConnections(4 * time.Second) {
		srv.Shutdown()

		return nil, fmt.Errorf("embedded queue server did not become ready")
	}

	nc, err := nats.Connect("", nats.InProcessServer(srv))

	if err != nil {
		srv.Shutdown()

		return nil, fmt.Errorf("failed to connect to embedded queue server: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	jobs, err := newDurable(ctx, nc, storage, cfg.DLQMaxAge)

	if err != nil {
		nc.Close()
		srv.Shutdown()

		return nil, err
	}

	return &embedded{
		durable: jobs,
		srv:     srv,
		nc:      nc,
	}, nil
}

func (e *embedded) Publish(_ context.Context, subject string, payload []byte) error {
	if err := e.nc.Publish(subject, payload); err != nil {
		return fmt.Errorf("failed to publish queue message: %w", err)
	}

	return nil
}

func (e *embedded) Subscribe(_ context.Context, subject string, handler func(payload []byte)) (func() error, error) {
	sub, err := e.nc.Subscribe(subject, func(msg *nats.Msg) {
		handler(msg.Data)
	})

	if err != nil {
		return nil, fmt.Errorf("failed to subscribe to queue subject: %w", err)
	}

	return sub.Unsubscribe, nil
}

func (e *embedded) Ready(ctx context.Context) error {
	if !e.srv.ReadyForConnections(time.Second) {
		return fmt.Errorf("embedded queue server is not ready")
	}

	return e.ready(ctx)
}

func (e *embedded) Close() error {
	if e.stopAdvisory != nil {
		_ = e.stopAdvisory()
	}

	if err := e.nc.Drain(); err != nil {
		e.nc.Close()
	}

	e.srv.Shutdown()

	return nil
}
