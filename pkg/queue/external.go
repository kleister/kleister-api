package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// external implements Broker by connecting to a standalone NATS server or
// cluster.
type external struct {
	*durable

	nc *nats.Conn
}

func newExternal(cfg config.Queue) (Broker, error) {
	// The client stops reconnecting after 60 attempts by default, which would
	// leave this instance without a queue for good after a longer outage of
	// the NATS server. Keep trying, subscriptions are restored on reconnect.
	opts := []nats.Option{
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2 * time.Second),
	}

	if cfg.Username != "" {
		opts = append(opts, nats.UserInfo(cfg.Username, cfg.Password))
	}

	if cfg.Token != "" {
		opts = append(opts, nats.Token(cfg.Token))
	}

	nc, err := nats.Connect(cfg.Address, opts...)

	if err != nil {
		return nil, fmt.Errorf("failed to connect to queue server: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	jobs, err := newDurable(ctx, nc, jetstream.FileStorage, cfg.DLQMaxAge)

	if err != nil {
		nc.Close()

		return nil, err
	}

	return &external{
		durable: jobs,
		nc:      nc,
	}, nil
}

func (e *external) Publish(_ context.Context, subject string, payload []byte) error {
	if err := e.nc.Publish(subject, payload); err != nil {
		return fmt.Errorf("failed to publish queue message: %w", err)
	}

	return nil
}

func (e *external) Subscribe(_ context.Context, subject string, handler func(payload []byte)) (func() error, error) {
	sub, err := e.nc.Subscribe(subject, func(msg *nats.Msg) {
		handler(msg.Data)
	})

	if err != nil {
		return nil, fmt.Errorf("failed to subscribe to queue subject: %w", err)
	}

	return sub.Unsubscribe, nil
}

func (e *external) Ready(ctx context.Context) error {
	if e.nc.Status() != nats.CONNECTED {
		return fmt.Errorf("queue server is not connected")
	}

	return e.ready(ctx)
}

func (e *external) Close() error {
	if e.stopAdvisory != nil {
		_ = e.stopAdvisory()
	}

	if err := e.nc.Drain(); err != nil {
		e.nc.Close()
	}

	return nil
}
