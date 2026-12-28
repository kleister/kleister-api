package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kleister/kleister-api/pkg/tracing"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/attribute"
)

const (
	// deadStream is the JetStream stream that keeps the jobs nobody could
	// work, until they are retried, discarded or too old.
	deadStream = "JOBS_DLQ"

	// deadPrefix is the subject prefix of the dead letters, a job of the
	// queue "cleanup" lives on dlq.cleanup.
	deadPrefix = "dlq."

	// defaultDeadLetterMaxAge is how long a dead letter is kept when the
	// configuration does not say.
	defaultDeadLetterMaxAge = 720 * time.Hour

	// maxErrorLength limits the error text of a dead letter.
	maxErrorLength = 512

	// reasonExhausted is the reason of a job whose worker never gave a result.
	reasonExhausted = "exhausted its delivery attempts without a result"

	headerQueue     = "Kleister-Queue"
	headerError     = "Kleister-Error"
	headerAttempts  = "Kleister-Attempts"
	headerFailedAt  = "Kleister-Failed-At"
	headerMessageID = "Kleister-Message-Id"
)

// ErrDeadLetterNotFound is returned for a sequence that is not in the dead
// letter queue, because it was retried, discarded or has expired.
var ErrDeadLetterNotFound = errors.New("dead letter not found")

// DeadLetter describes a job in the dead letter queue. It carries no payload,
// a payload may hold secrets and is only ever re-enqueued as it is.
type DeadLetter struct {
	// Sequence identifies the entry for retry and discard.
	Sequence uint64

	// Queue is the name of the queue the job came from.
	Queue string

	// Error is the shortened last error of the job.
	Error string

	// Attempts is how often the job was tried.
	Attempts int

	// FailedAt is when the job was moved to the dead letter queue.
	FailedAt time.Time

	// TraceID is the trace the job was enqueued in, if any.
	TraceID string

	// MessageID is the id the job was enqueued with, if any.
	MessageID string

	// Size is the size of the payload in bytes.
	Size int
}

// secretPattern matches what must never be kept in a dead letter: access
// tokens and values that follow words like token or password.
var secretPattern = regexp.MustCompile(`(?i)(klt_[a-z0-9_]+|(?:token|password|secret|authorization|bearer)["']?\s*[=:]?\s*\S+)`)

// shorten makes an error text fit for a header: one line, bounded, without
// anything that looks like a credential.
func shorten(text string) string {
	text = secretPattern.ReplaceAllString(text, "[redacted]")
	text = strings.Join(strings.Fields(text), " ")

	if len(text) > maxErrorLength {
		text = text[:maxErrorLength-3] + "..."
	}

	return text
}

// OnDeadLetter registers a function that is called for every job that is
// moved to the dead letter queue by this process, with the name of its queue.
func (d *durable) OnDeadLetter(hook func(queue string)) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.hook = hook
}

// deadLetter keeps a job that nobody could work. The payload is copied as it
// is, the headers say where it came from and why it failed.
func (d *durable) deadLetter(ctx context.Context, name string, payload []byte, original nats.Header, reason string, attempts int, dedupe string) error {
	ctx, span := tracing.Start(
		ctx,
		"job dead letter",
		attribute.String("job.name", name),
		attribute.Int("job.attempts", attempts),
	)
	defer span.End()

	msg := &nats.Msg{
		Subject: deadPrefix + name,
		Data:    payload,
		Header:  nats.Header{},
	}

	msg.Header.Set(headerQueue, name)
	msg.Header.Set(headerError, shorten(reason))
	msg.Header.Set(headerAttempts, strconv.Itoa(attempts))
	msg.Header.Set(headerFailedAt, time.Now().UTC().Format(time.RFC3339Nano))

	id := original.Get(nats.MsgIdHdr)

	if id != "" {
		msg.Header.Set(headerMessageID, id)
	}

	for _, key := range []string{tracing.HeaderTraceParent, tracing.HeaderTraceState} {
		if value := original.Get(key); value != "" {
			msg.Header.Set(key, value)
		}
	}

	// A job of this trace shows up in the trace even when the original
	// headers carried none.
	carrier := map[string]string{}
	tracing.InjectMissing(ctx, carrier)

	for key, value := range carrier {
		msg.Header.Set(key, value)
	}

	// The same job moved twice, by the worker and by the advisory of a
	// replica, is kept once.
	opts := []jetstream.PublishOpt{}

	if dedupe != "" {
		opts = append(opts, jetstream.WithMsgID(dedupe))
	}

	if _, err := d.js.PublishMsg(ctx, msg, opts...); err != nil {
		tracing.Fail(span, err)

		return fmt.Errorf("failed to move job %s to the dead letter queue: %w", name, err)
	}

	d.mu.RLock()
	hook := d.hook
	d.mu.RUnlock()

	if hook != nil {
		hook(name)
	}

	return nil
}

// advisory is the part of the max deliveries advisory of JetStream we use.
type advisory struct {
	Stream     string `json:"stream"`
	Consumer   string `json:"consumer"`
	StreamSeq  uint64 `json:"stream_seq"`
	Deliveries uint64 `json:"deliveries"`
}

// watchExhausted moves the jobs whose worker never gave a result, because the
// process crashed or hung on every delivery, to the dead letter queue. The
// advisory goes to every replica, a queue group lets one of them move it.
func (d *durable) watchExhausted() error {
	sub, err := d.nc.QueueSubscribe(
		"$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES."+jobStream+".*",
		"dlq",
		func(msg *nats.Msg) {
			var event advisory

			if err := json.Unmarshal(msg.Data, &event); err != nil || event.StreamSeq == 0 {
				return
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if err := d.moveExhausted(ctx, event); err != nil {
				slog.Error(
					"Failed to move exhausted job to the dead letter queue",
					slog.Any("error", err),
					slog.String("job", event.Consumer),
					slog.Uint64("sequence", event.StreamSeq),
				)
			}
		},
	)

	if err != nil {
		return fmt.Errorf("failed to watch the exhausted jobs: %w", err)
	}

	d.stopAdvisory = sub.Unsubscribe

	return nil
}

// moveExhausted copies the job of the advisory to the dead letter queue and
// removes it from its queue.
func (d *durable) moveExhausted(ctx context.Context, event advisory) error {
	stream, err := d.js.Stream(ctx, jobStream)

	if err != nil {
		return err
	}

	raw, err := stream.GetMsg(ctx, event.StreamSeq)

	if err != nil {
		if errors.Is(err, jetstream.ErrMsgNotFound) {
			return nil
		}

		return err
	}

	name := strings.TrimPrefix(raw.Subject, jobPrefix)
	header := raw.Header

	if header == nil {
		header = nats.Header{}
	}

	dedupe := fmt.Sprintf("%s-%d", jobStream, event.StreamSeq)

	if err := d.deadLetter(ctx, name, raw.Data, header, reasonExhausted, int(event.Deliveries), dedupe); err != nil {
		return err
	}

	if err := stream.DeleteMsg(ctx, event.StreamSeq); err != nil && !errors.Is(err, jetstream.ErrMsgNotFound) {
		return err
	}

	return nil
}

// DeadLetterQuery selects a page of the dead letter queue. The queue is read
// by stream sequence, which is the order the jobs arrived in, so a page costs
// the entries it returns and never the size of the queue.
type DeadLetterQuery struct {
	// Limit is the most entries of the page, 50 when not positive.
	Limit int

	// Cursor is the sequence of the last entry of the previous page, zero
	// starts at the oldest entry, or at the newest one when Descending.
	Cursor uint64

	// Skip drops that many entries before the page starts, it walks them.
	Skip int

	// Descending lists the newest entry first.
	Descending bool
}

// DeadLetters lists a page of the dead letters. The returned cursor is the one
// for the next page, zero when there is none.
func (d *durable) DeadLetters(ctx context.Context, query DeadLetterQuery) ([]DeadLetter, uint64, error) {
	stream, err := d.js.Stream(ctx, deadStream)

	if err != nil {
		return nil, 0, fmt.Errorf("failed to open the dead letter queue: %w", err)
	}

	info, err := stream.Info(ctx)

	if err != nil {
		return nil, 0, fmt.Errorf("failed to read the dead letter queue: %w", err)
	}

	if query.Limit <= 0 {
		query.Limit = 50
	}

	var (
		first = info.State.FirstSeq
		last  = info.State.LastSeq
	)

	if info.State.Msgs == 0 {
		return []DeadLetter{}, 0, nil
	}

	// at returns the entry at the sequence or the next one in the direction
	// of the walk, nil when the walk has left the queue.
	at := func(seq uint64) (*jetstream.RawStreamMsg, error) {
		if query.Descending {
			// The queue can only be asked for the next entry, so a walk
			// downwards steps over the sequences that were removed.
			for ; seq >= first && seq > 0; seq-- {
				raw, err := stream.GetMsg(ctx, seq)

				if err == nil {
					return raw, nil
				}

				if !errors.Is(err, jetstream.ErrMsgNotFound) {
					return nil, err
				}
			}

			return nil, nil
		}

		if seq < first {
			seq = first
		}

		if seq > last {
			return nil, nil
		}

		raw, err := stream.GetMsg(ctx, seq, jetstream.WithGetMsgSubject(deadPrefix+">"))

		if err != nil {
			if errors.Is(err, jetstream.ErrMsgNotFound) {
				return nil, nil
			}

			return nil, err
		}

		return raw, nil
	}

	step := func(seq uint64) uint64 {
		if query.Descending {
			return seq - 1
		}

		return seq + 1
	}

	var start uint64

	switch {
	case query.Cursor == 0 && query.Descending:
		start = last
	case query.Cursor == 0:
		start = first
	case query.Descending && query.Cursor <= first:
		return []DeadLetter{}, 0, nil
	default:
		start = step(query.Cursor)
	}

	result := []DeadLetter{}
	skip := query.Skip

	for {
		raw, err := at(start)

		if err != nil {
			return nil, 0, fmt.Errorf("failed to read the dead letter queue: %w", err)
		}

		if raw == nil {
			return result, 0, nil
		}

		start = step(raw.Sequence)

		if skip > 0 {
			skip--

			continue
		}

		if len(result) == query.Limit {
			// Another page exists only if something follows the last entry.
			return result, result[len(result)-1].Sequence, nil
		}

		result = append(result, toDeadLetter(raw))
	}
}

func toDeadLetter(raw *jetstream.RawStreamMsg) DeadLetter {
	attempts, _ := strconv.Atoi(raw.Header.Get(headerAttempts))
	failed, err := time.Parse(time.RFC3339Nano, raw.Header.Get(headerFailedAt))

	if err != nil {
		failed = raw.Time
	}

	return DeadLetter{
		Sequence:  raw.Sequence,
		Queue:     raw.Header.Get(headerQueue),
		Error:     raw.Header.Get(headerError),
		Attempts:  attempts,
		FailedAt:  failed,
		TraceID:   traceID(raw.Header.Get(tracing.HeaderTraceParent)),
		MessageID: raw.Header.Get(headerMessageID),
		Size:      len(raw.Data),
	}
}

// traceID extracts the trace id of a W3C traceparent header.
func traceID(parent string) string {
	parts := strings.Split(parent, "-")

	if len(parts) < 4 {
		return ""
	}

	return parts[1]
}

// RetryDead puts a dead letter back on its queue as a new job and removes it
// from the dead letter queue. It can be repeated: the new job has an id of its
// own for the entry, so a retry that was interrupted before the removal
// enqueues nothing twice.
func (d *durable) RetryDead(ctx context.Context, sequence uint64) error {
	ctx, span := tracing.Start(
		ctx,
		"job dead letter retry",
		attribute.Int64("job.dead_letter.sequence", int64(sequence)),
	)
	defer span.End()

	stream, raw, err := d.dead(ctx, sequence)

	if err != nil {
		tracing.Fail(span, err)

		return err
	}

	name := raw.Header.Get(headerQueue)

	span.SetAttributes(attribute.String("job.name", name))

	if err := d.Enqueue(ctx, name, fmt.Sprintf("retry-%d", sequence), raw.Data); err != nil {
		tracing.Fail(span, err)

		return err
	}

	return d.remove(ctx, stream, sequence)
}

// DiscardDead removes a dead letter for good.
func (d *durable) DiscardDead(ctx context.Context, sequence uint64) error {
	ctx, span := tracing.Start(
		ctx,
		"job dead letter discard",
		attribute.Int64("job.dead_letter.sequence", int64(sequence)),
	)
	defer span.End()

	stream, _, err := d.dead(ctx, sequence)

	if err != nil {
		tracing.Fail(span, err)

		return err
	}

	return d.remove(ctx, stream, sequence)
}

// CountDead returns how many jobs are in the dead letter queue.
func (d *durable) CountDead(ctx context.Context) (int64, error) {
	stream, err := d.js.Stream(ctx, deadStream)

	if err != nil {
		return 0, fmt.Errorf("failed to open the dead letter queue: %w", err)
	}

	info, err := stream.Info(ctx)

	if err != nil {
		return 0, fmt.Errorf("failed to read the dead letter queue: %w", err)
	}

	return int64(info.State.Msgs), nil
}

// dead reads the entry of a sequence, it must be a dead letter.
func (d *durable) dead(ctx context.Context, sequence uint64) (jetstream.Stream, *jetstream.RawStreamMsg, error) {
	stream, err := d.js.Stream(ctx, deadStream)

	if err != nil {
		return nil, nil, fmt.Errorf("failed to open the dead letter queue: %w", err)
	}

	raw, err := stream.GetMsg(ctx, sequence)

	if err != nil {
		if errors.Is(err, jetstream.ErrMsgNotFound) {
			return nil, nil, ErrDeadLetterNotFound
		}

		return nil, nil, fmt.Errorf("failed to read the dead letter queue: %w", err)
	}

	return stream, raw, nil
}

func (d *durable) remove(ctx context.Context, stream jetstream.Stream, sequence uint64) error {
	if err := stream.DeleteMsg(ctx, sequence); err != nil && !errors.Is(err, jetstream.ErrMsgNotFound) {
		return fmt.Errorf("failed to remove the dead letter: %w", err)
	}

	return nil
}
