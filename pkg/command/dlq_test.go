package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/stretchr/testify/require"
)

func TestDeadLetterCommands(t *testing.T) {
	queue.SetRetryDelay(10 * time.Millisecond)
	t.Cleanup(func() { queue.SetRetryDelay(30 * time.Second) })

	ctx := context.Background()

	broker, err := queue.New(config.Queue{Embedded: config.QueueEmbedded{Store: config.QueueStoreMemory}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	stop, err := broker.Work(ctx, "broken", func(context.Context, []byte) error {
		return queue.Permanent(errors.New("cannot parse"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "broken", "", []byte("secret payload")))

	require.Eventually(t, func() bool {
		count, err := broker.CountDead(ctx)

		return err == nil && count == 1
	}, 5*time.Second, 20*time.Millisecond)

	var table bytes.Buffer

	require.NoError(t, listDead(ctx, &table, broker, "table"))
	require.Contains(t, table.String(), "SEQUENCE")
	require.Contains(t, table.String(), "broken")
	require.Contains(t, table.String(), "cannot parse")
	require.NotContains(t, table.String(), "secret payload")

	var out bytes.Buffer

	require.NoError(t, listDead(ctx, &out, broker, "json"))

	rows := []deadRow{}
	require.NoError(t, json.Unmarshal(out.Bytes(), &rows))
	require.Len(t, rows, 1)
	require.Equal(t, "broken", rows[0].Queue)
	require.NotContains(t, out.String(), "secret payload")

	require.Error(t, listDead(ctx, &out, broker, "xml"))

	// The bad input of the commands.
	require.Error(t, settleDead(ctx, &out, broker, "abc", queue.Broker.RetryDead, "retried"))
	require.Error(t, settleDead(ctx, &out, broker, "0", queue.Broker.RetryDead, "retried"))

	out.Reset()

	require.NoError(t, settleDead(ctx, &out, broker, "1", queue.Broker.DiscardDead, "discarded"))
	require.Contains(t, out.String(), "Dead letter 1 discarded")
	require.ErrorIs(t, settleDead(ctx, &out, broker, "1", queue.Broker.DiscardDead, "discarded"), queue.ErrDeadNotFound)
	require.ErrorIs(t, settleDead(ctx, &out, broker, "1", queue.Broker.RetryDead, "retried"), queue.ErrDeadNotFound)
}
