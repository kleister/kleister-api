package queue

import (
	"context"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedPublishSubscribe(t *testing.T) {
	broker, err := New(config.Queue{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	ctx := context.Background()
	require.NoError(t, broker.Ready(ctx))

	got := make(chan []byte, 1)
	unsub, err := broker.Subscribe(ctx, "test.subject", func(p []byte) { got <- p })
	require.NoError(t, err)

	require.NoError(t, broker.Publish(ctx, "test.subject", []byte("hello")))

	select {
	case p := <-got:
		require.Equal(t, "hello", string(p))
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for message")
	}

	require.NoError(t, unsub())
}

func TestEmbeddedPublishWithoutSubscriberIsDropped(t *testing.T) {
	broker, err := New(config.Queue{Driver: "embedded"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	require.NoError(t, broker.Publish(context.Background(), "nobody.listens", []byte("x")))
}
