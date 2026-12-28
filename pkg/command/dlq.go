package command

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/spf13/cobra"
)

var (
	serverDLQCmd = &cobra.Command{
		Use:   "dlq",
		Short: "Work with the dead letter queue",
		Long: `Lists, retries and discards the jobs of the durable queue that failed for
good. It talks to the queue the settings name, the embedded queue keeps its
state under queue.embedded.path and only one process can open it, so stop the
server first or use an external queue (queue.driver=nats). Payloads are never
printed.`,
		Args: cobra.NoArgs,
	}

	serverDLQListCmd = &cobra.Command{
		Use:   "list",
		Short: "List the dead letters",
		Run:   serverDLQListAction,
		Args:  cobra.NoArgs,
	}

	serverDLQRetryCmd = &cobra.Command{
		Use:   "retry <sequence>",
		Short: "Enqueue a dead letter as a new job and remove it",
		Run:   serverDLQRetryAction,
		Args:  cobra.ExactArgs(1),
	}

	serverDLQDiscardCmd = &cobra.Command{
		Use:   "discard <sequence>",
		Short: "Remove a dead letter without working it again",
		Run:   serverDLQDiscardAction,
		Args:  cobra.ExactArgs(1),
	}
)

func init() {
	serverCmd.AddCommand(serverDLQCmd)

	serverDLQCmd.AddCommand(serverDLQListCmd, serverDLQRetryCmd, serverDLQDiscardCmd)

	serverDLQListCmd.Flags().String("format", "table", "Output format, either table or json")
}

// openDLQ opens the queue of the settings, tests replace it.
var openDLQ = func() (queue.Broker, error) {
	return queue.New(cfg.Queue)
}

func serverDLQListAction(ccmd *cobra.Command, _ []string) {
	format, _ := ccmd.Flags().GetString("format")

	broker, err := openDLQ()

	if err != nil {
		common.Fail(err, "Failed to open the queue")
	}

	defer func() { _ = broker.Close() }()

	if err := listDead(ccmd.Context(), ccmd.OutOrStdout(), broker, format); err != nil {
		common.Fail(err, "Failed to list the dead letters")
	}
}

func serverDLQRetryAction(ccmd *cobra.Command, args []string) {
	settleDeadAction(ccmd, args[0], queue.Broker.RetryDead, "Failed to retry the dead letter", "retried")
}

func serverDLQDiscardAction(ccmd *cobra.Command, args []string) {
	settleDeadAction(ccmd, args[0], queue.Broker.DiscardDead, "Failed to discard the dead letter", "discarded")
}

func settleDeadAction(ccmd *cobra.Command, arg string, settle func(queue.Broker, context.Context, uint64) error, failure, done string) {
	broker, err := openDLQ()

	if err != nil {
		common.Fail(err, "Failed to open the queue")
	}

	defer func() { _ = broker.Close() }()

	if err := settleDead(ccmd.Context(), ccmd.OutOrStdout(), broker, arg, settle, done); err != nil {
		common.Fail(err, failure)
	}
}

// settleDead retries or discards one dead letter by its sequence.
func settleDead(ctx context.Context, w io.Writer, broker queue.Broker, arg string, settle func(queue.Broker, context.Context, uint64) error, done string) error {
	seq, err := strconv.ParseUint(arg, 10, 64)

	if err != nil || seq == 0 {
		return fmt.Errorf("%q is no sequence of a dead letter", arg)
	}

	if err := settle(broker, ctx, seq); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(w, "Dead letter %d %s\n", seq, done)

	return nil
}

// deadRow is a dead letter as printed, without its payload.
type deadRow struct {
	Sequence uint64    `json:"sequence"`
	Queue    string    `json:"queue"`
	Attempts int       `json:"attempts"`
	FailedAt time.Time `json:"failed_at"`
	Reason   string    `json:"reason"`
	Error    string    `json:"error"`
	TraceID  string    `json:"trace_id,omitempty"`
	Size     int       `json:"size"`
}

// listDead prints every dead letter.
func listDead(ctx context.Context, w io.Writer, broker queue.Broker, format string) error {
	if format != "table" && format != "json" {
		return fmt.Errorf("unknown format %q, use table or json", format)
	}

	rows := []deadRow{}
	cursor := uint64(0)

	for {
		letters, next, err := broker.DeadLetters(ctx, queue.MaxDeadPage, cursor)

		if err != nil {
			return err
		}

		for _, letter := range letters {
			rows = append(rows, deadRow{
				Sequence: letter.Sequence,
				Queue:    letter.Queue,
				Attempts: letter.Attempts,
				FailedAt: letter.FailedAt,
				Reason:   letter.Reason,
				Error:    letter.Error,
				TraceID:  letter.TraceID,
				Size:     letter.Size,
			})
		}

		if next == 0 {
			break
		}

		cursor = next
	}

	if format == "json" {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")

		return encoder.Encode(rows)
	}

	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

	_, _ = fmt.Fprintln(table, "SEQUENCE\tQUEUE\tATTEMPTS\tFAILED AT\tREASON\tERROR")

	for _, row := range rows {
		_, _ = fmt.Fprintf(table, "%d\t%s\t%d\t%s\t%s\t%s\n", row.Sequence, row.Queue, row.Attempts, row.FailedAt.Format(time.RFC3339), row.Reason, row.Error)
	}

	return table.Flush()
}
