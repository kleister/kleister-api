package queue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/kleister/kleister-api/pkg/tracing"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
)

const (
	// dlqStream is the JetStream stream that holds the dead letters.
	dlqStream = "JOBS_DLQ"

	// dlqPrefix is the subject prefix of the dead letters, a dead job of the
	// queue "cleanup" lives on dlq.cleanup.
	dlqPrefix = "dlq."

	// advisorySubject is where the server tells that a job ran out of
	// deliveries without a result.
	advisorySubject = "$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES." + jobStream + ".*"

	// deadReasonExhausted is the reason of a job whose worker never reported
	// a result, it died on it.
	deadReasonExhausted = "exhausted its delivery attempts without a result"

	// maxErrorLength cuts the error stored with a dead letter.
	maxErrorLength = 512

	// MaxDeadPage is the most dead letters one call lists.
	MaxDeadPage = 500
)

// DeadQuery selects a page of the dead letters.
type DeadQuery struct {
	// Limit is the page size, at most MaxDeadPage.
	Limit int

	// Cursor is the sequence the page continues after (before, when
	// newest first), 0 starts at the beginning of the order.
	Cursor uint64

	// Skip steps over that many letters first, for a page by offset.
	Skip int

	// NewestFirst walks the queue from the latest letter back.
	NewestFirst bool
}

// The headers of a dead letter, the payload is the one of the job.
const (
	headerQueue    = "Dlq-Queue"
	headerError    = "Dlq-Error"
	headerReason   = "Dlq-Reason"
	headerAttempts = "Dlq-Attempts"
	headerFailedAt = "Dlq-Failed-At"
	headerMsgID    = "Dlq-Msg-Id"
	headerTrace    = tracing.HeaderTraceParent
)

// ErrDeadNotFound is returned for a sequence that is not (or no longer) in the
// dead letter queue.
var ErrDeadNotFound = errors.New("dead letter not found")

// DeadLetter is a job that failed for good. The payload is never part of it,
// it may hold data that does not belong on a screen.
type DeadLetter struct {
	// Sequence identifies it in the dead letter queue.
	Sequence uint64

	// Queue is the durable queue the job came from.
	Queue string

	// Error is what the last attempt failed with, shortened.
	Error string

	// Reason says why the job moved, "failed permanently" for example.
	Reason string

	// Attempts is how often the job was delivered.
	Attempts int

	// FailedAt is when the job moved to the dead letter queue.
	FailedAt time.Time

	// TraceID is the trace the job was enqueued in, empty without one.
	TraceID string

	// Size is the size of the payload in bytes.
	Size int
}

// deadObserver is told about every job that moves to the dead letter queue,
// the collector of the metrics counts them.
var deadObserver atomic.Pointer[func(queue string)]

// observeDead reports a dead letter of the queue.
func observeDead(queue string) {
	if observer := deadObserver.Load(); observer != nil {
		(*observer)(queue)
	}
}

// oneLine shortens a text, drops control characters and keeps it on a line, so
// it is fit for a header and for a log.
func oneLine(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}

		return r
	}, text)

	text = strings.TrimSpace(text)

	if len(text) > maxErrorLength {
		text = strings.ToValidUTF8(text[:maxErrorLength], "") + "..."
	}

	return text
}

// deadLetter moves the message of a job that failed in this process.
func (d *durable) deadLetter(ctx context.Context, name string, msg jetstream.Msg, errText, reason string, attempts uint64) error {
	meta, err := msg.Metadata()

	if err != nil {
		return fmt.Errorf("failed to read the metadata of the job: %w", err)
	}

	return d.publishDead(ctx, name, msg.Data(), nats.Header(msg.Headers()), errText, reason, attempts, meta.Sequence.Stream)
}

// publishDead stores a dead letter. The sequence of the job in its stream is
// the message id, so the two ways a job moves (its handler failed, its
// deliveries ran out) never leave two letters of one job.
func (d *durable) publishDead(ctx context.Context, name string, data []byte, original nats.Header, errText, reason string, attempts, streamSeq uint64) error {
	ctx, span := tracing.Start(
		ctx,
		"queue dead letter",
		attribute.String("queue.name", name),
		attribute.String("queue.dead_reason", reason),
		attribute.Int64("queue.attempts", int64(attempts)),
	)
	defer span.End()

	msg := nats.NewMsg(dlqPrefix + name)
	msg.Data = data

	msg.Header.Set(headerQueue, name)
	msg.Header.Set(headerError, oneLine(errText))
	msg.Header.Set(headerReason, reason)
	msg.Header.Set(headerAttempts, strconv.FormatUint(attempts, 10))
	msg.Header.Set(headerFailedAt, time.Now().UTC().Format(time.RFC3339))

	if id := original.Get(nats.MsgIdHdr); id != "" {
		msg.Header.Set(headerMsgID, id)
	}

	if trace := original.Get(headerTrace); trace != "" {
		msg.Header.Set(headerTrace, trace)
	}

	if _, err := d.js.PublishMsg(ctx, msg, jetstream.WithMsgID(fmt.Sprintf("dead-%d", streamSeq))); err != nil {
		tracing.Fail(span, err)

		return fmt.Errorf("failed to publish the dead letter of job %s: %w", name, err)
	}

	observeDead(name)

	return nil
}

func parseDead(raw *jetstream.RawStreamMsg) DeadLetter {
	letter := DeadLetter{
		Sequence: raw.Sequence,
		Queue:    raw.Header.Get(headerQueue),
		Error:    raw.Header.Get(headerError),
		Reason:   raw.Header.Get(headerReason),
		FailedAt: raw.Time,
		Size:     len(raw.Data),
	}

	if letter.Queue == "" {
		letter.Queue = strings.TrimPrefix(raw.Subject, dlqPrefix)
	}

	letter.Attempts, _ = strconv.Atoi(raw.Header.Get(headerAttempts))

	if at, err := time.Parse(time.RFC3339, raw.Header.Get(headerFailedAt)); err == nil {
		letter.FailedAt = at
	}

	// traceparent is version-traceid-spanid-flags.
	if parts := strings.Split(raw.Header.Get(headerTrace), "-"); len(parts) == 4 {
		letter.TraceID = parts[1]
	}

	return letter
}

// DeadLetters lists the dead letters by walking the stream from the cursor.
// Nothing is read beyond the page, so the cost does not grow with the size of
// the queue (Skip excepted, it steps over that many letters first).
func (d *durable) DeadLetters(ctx context.Context, query DeadQuery) ([]DeadLetter, uint64, error) {
	ctx, span := tracing.Start(ctx, "queue dead letters list")
	defer span.End()

	limit := query.Limit

	if limit <= 0 || limit > MaxDeadPage {
		limit = MaxDeadPage
	}

	stream, err := d.js.Stream(ctx, dlqStream)

	if err != nil {
		tracing.Fail(span, err)

		return nil, 0, fmt.Errorf("failed to open the dead letter queue: %w", err)
	}

	info, err := stream.Info(ctx)

	if err != nil {
		tracing.Fail(span, err)

		return nil, 0, fmt.Errorf("failed to read the dead letter queue: %w", err)
	}

	first, last := info.State.FirstSeq, info.State.LastSeq
	letters := []DeadLetter{}

	if info.State.Msgs == 0 {
		return letters, 0, nil
	}

	// step moves along the stream, in the direction of the order.
	seq, step, inside := first, int64(1), func(n uint64) bool { return n <= last }

	if query.NewestFirst {
		seq, step, inside = last, -1, func(n uint64) bool { return n >= first && n != 0 }

		if query.Cursor != 0 {
			seq = min(last, query.Cursor-1)
		}
	} else if query.Cursor != 0 {
		seq = max(first, query.Cursor+1)
	}

	skip := query.Skip

	for ; inside(seq); seq = uint64(int64(seq) + step) {
		raw, err := stream.GetMsg(ctx, seq)

		if err != nil {
			if errors.Is(err, jetstream.ErrMsgNotFound) {
				continue
			}

			tracing.Fail(span, err)

			return nil, 0, fmt.Errorf("failed to read dead letter %d: %w", seq, err)
		}

		if skip > 0 {
			skip--

			continue
		}

		if len(letters) == limit {
			// One more exists, so the page has a successor.
			return letters, letters[len(letters)-1].Sequence, nil
		}

		letters = append(letters, parseDead(raw))
	}

	span.SetAttributes(attribute.Int("queue.dead_letters", len(letters)))

	return letters, 0, nil
}

// CountDead returns how many dead letters wait.
func (d *durable) CountDead(ctx context.Context) (uint64, error) {
	stream, err := d.js.Stream(ctx, dlqStream)

	if err != nil {
		return 0, fmt.Errorf("failed to open the dead letter queue: %w", err)
	}

	info, err := stream.Info(ctx)

	if err != nil {
		return 0, fmt.Errorf("failed to read the dead letter queue: %w", err)
	}

	return info.State.Msgs, nil
}

// RetryDead enqueues the dead letter as a new job of its queue and removes it.
// The job id derives from the sequence, so a retry that is repeated before
// the removal went through does not enqueue the job twice.
func (d *durable) RetryDead(ctx context.Context, seq uint64) error {
	ctx, span := tracing.Start(ctx, "queue dead letter retry")
	defer span.End()

	stream, raw, err := d.readDead(ctx, seq)

	if err != nil {
		tracing.Fail(span, err)

		return err
	}

	letter := parseDead(raw)

	span.SetAttributes(attribute.String("queue.name", letter.Queue))

	msg := nats.NewMsg(jobPrefix + letter.Queue)
	msg.Data = raw.Data

	if trace := raw.Header.Get(headerTrace); trace != "" {
		msg.Header.Set(headerTrace, trace)
	}

	if _, err := d.js.PublishMsg(ctx, msg, jetstream.WithMsgID(fmt.Sprintf("retry-%d", seq))); err != nil {
		tracing.Fail(span, err)

		return fmt.Errorf("failed to enqueue dead letter %d again: %w", seq, err)
	}

	return d.remove(ctx, stream, seq)
}

// DiscardDead removes the dead letter without working it again.
func (d *durable) DiscardDead(ctx context.Context, seq uint64) error {
	ctx, span := tracing.Start(ctx, "queue dead letter discard")
	defer span.End()

	stream, _, err := d.readDead(ctx, seq)

	if err != nil {
		tracing.Fail(span, err)

		return err
	}

	return d.remove(ctx, stream, seq)
}

func (d *durable) remove(ctx context.Context, stream jetstream.Stream, seq uint64) error {
	if err := stream.DeleteMsg(ctx, seq); err != nil && !errors.Is(err, jetstream.ErrMsgNotFound) {
		return fmt.Errorf("failed to remove dead letter %d: %w", seq, err)
	}

	return nil
}

// readDead reads one dead letter of the stream.
func (d *durable) readDead(ctx context.Context, seq uint64) (jetstream.Stream, *jetstream.RawStreamMsg, error) {
	stream, err := d.js.Stream(ctx, dlqStream)

	if err != nil {
		return nil, nil, fmt.Errorf("failed to open the dead letter queue: %w", err)
	}

	raw, err := stream.GetMsg(ctx, seq)

	if err != nil {
		if errors.Is(err, jetstream.ErrMsgNotFound) {
			return nil, nil, ErrDeadNotFound
		}

		return nil, nil, fmt.Errorf("failed to read dead letter %d: %w", seq, err)
	}

	return stream, raw, nil
}

// collector reports the dead letters as metrics.
type collector struct {
	broker  Broker
	gauge   *prometheus.Desc
	counter *prometheus.CounterVec
}

// NewCollector returns a Prometheus collector for the dead letter queue:
// <namespace>_job_dead_letters, the number of dead letters read at every
// scrape, and <namespace>_job_dead_letters_total{queue}, the jobs that moved
// there in this process. Register it once per process.
func NewCollector(namespace string, broker Broker) prometheus.Collector {
	c := &collector{
		broker: broker,
		gauge: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "", "job_dead_letters"),
			"Number of jobs in the dead letter queue.",
			nil,
			nil,
		),
		counter: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: namespace,
				Name:      "job_dead_letters_total",
				Help:      "Total number of jobs that moved to the dead letter queue.",
			},
			[]string{"queue"},
		),
	}

	observer := func(queue string) { c.counter.WithLabelValues(queue).Inc() }
	deadObserver.Store(&observer)

	return c
}

// Describe implements prometheus.Collector.
func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.gauge

	c.counter.Describe(ch)
}

// Collect implements prometheus.Collector.
func (c *collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// A queue that cannot be read has no value, a zero would hide it.
	if count, err := c.broker.CountDead(ctx); err == nil {
		ch <- prometheus.MustNewConstMetric(c.gauge, prometheus.GaugeValue, float64(count))
	}

	c.counter.Collect(ch)
}
