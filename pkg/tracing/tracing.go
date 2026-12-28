// Package tracing sets up OpenTelemetry and carries the trace context along
// the path of a request: the API request and the work that follows from it
// (queue messages, background jobs) are spans of one trace. The context
// travels as the W3C `traceparent` header, in HTTP requests and in the
// headers of queue messages.
package tracing

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kleister/kleister-api/pkg/config"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const scope = "github.com/kleister/kleister-api"

// Header names of the W3C trace context.
const (
	HeaderTraceParent = "traceparent"
	HeaderTraceState  = "tracestate"
)

var propagator = propagation.TraceContext{}

// ratioSampler samples new traces by a ratio that SetSampleRatio can change
// while the process runs (tracing.sample_ratio).
var ratioSampler = newLiveSampler()

type liveSampler struct {
	current atomic.Pointer[sdktrace.Sampler]
}

func newLiveSampler() *liveSampler {
	sampler := &liveSampler{}
	sampler.set(config.DefaultTracingSampleRatio)

	return sampler
}

func (s *liveSampler) set(ratio float64) {
	sampler := sdktrace.TraceIDRatioBased(ratio)
	s.current.Store(&sampler)
}

// SetSampleRatio changes the share of new traces that is recorded, 0 to 1. A
// ratio outside of it is ignored.
func SetSampleRatio(ratio float64) {
	if ratio < 0 || ratio > 1 {
		return
	}

	ratioSampler.set(ratio)
}

// ShouldSample implements sdktrace.Sampler.
func (s *liveSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	return (*s.current.Load()).ShouldSample(p)
}

// Description implements sdktrace.Sampler.
func (s *liveSampler) Description() string { return "LiveRatioBased" }

// Setup installs the tracer provider and the propagator and returns the
// function that flushes and stops it. Without an endpoint nothing is exported,
// but trace contexts are still created and propagated, so the trace id shows in
// logs and a trace that crosses into a process that does export stays whole.
func Setup(ctx context.Context, cfg config.Tracing, service, version string) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagator)

	ratio := cfg.SampleRatio

	if ratio < 0 || ratio > 1 {
		return nil, fmt.Errorf("tracing.sample_ratio must be between 0 and 1, not %v", ratio)
	}

	SetSampleRatio(ratio)

	options := []sdktrace.TracerProviderOption{
		// Child spans follow their parent, only new traces are sampled by ratio.
		sdktrace.WithSampler(sdktrace.ParentBased(ratioSampler)),
		sdktrace.WithResource(resource.NewSchemaless(
			attribute.String("service.name", service),
			attribute.String("service.version", version),
		)),
	}

	if cfg.Endpoint != "" {
		exporterOptions := []otlptracehttp.Option{otlptracehttp.WithEndpointURL(cfg.Endpoint)}

		exporter, err := otlptracehttp.New(ctx, exporterOptions...)

		if err != nil {
			return nil, fmt.Errorf("failed to create the trace exporter: %w", err)
		}

		options = append(options, sdktrace.WithBatcher(exporter))
	}

	provider := sdktrace.NewTracerProvider(options...)

	otel.SetTracerProvider(provider)

	return provider.Shutdown, nil
}

// Start begins a span as a child of the span in ctx (or a new trace).
func Start(ctx context.Context, name string, attributes ...attribute.KeyValue) (context.Context, trace.Span) {
	return otel.Tracer(scope).Start(ctx, name, trace.WithAttributes(attributes...))
}

// Fail marks a span as failed with the error.
func Fail(span trace.Span, err error) {
	if err == nil {
		return
	}

	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
}

// Inject writes the trace context of ctx into the carrier (outbox headers, NATS
// headers). It does nothing without a valid span in ctx.
func Inject(ctx context.Context, carrier map[string]string) {
	propagator.Inject(ctx, propagation.MapCarrier(carrier))
}

// InjectMissing is Inject for carriers that may already carry a context: what
// is there stays.
func InjectMissing(ctx context.Context, carrier map[string]string) {
	if carrier[HeaderTraceParent] != "" {
		return
	}

	Inject(ctx, carrier)
}

// Extract returns ctx with the remote trace context found by get (a header
// lookup), so spans started from it continue that trace.
func Extract(ctx context.Context, get func(key string) string) context.Context {
	return propagator.Extract(ctx, lookup(get))
}

// TraceID is the id of the trace in ctx for logs, empty without one.
func TraceID(ctx context.Context) string {
	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		return sc.TraceID().String()
	}

	return ""
}

// Logger returns the default logger with the trace id of ctx as an attribute,
// the plain default logger without a trace.
func Logger(ctx context.Context) *slog.Logger {
	if id := TraceID(ctx); id != "" {
		return slog.Default().With(
			slog.String("trace_id", id),
		)
	}

	return slog.Default()
}

type lookup func(key string) string

func (l lookup) Get(key string) string { return l(key) }
func (l lookup) Set(string, string)    {}
func (l lookup) Keys() []string        { return []string{HeaderTraceParent, HeaderTraceState} }

// StatusRecorder remembers the status a handler answered with and keeps the
// optional interfaces of the real writer reachable: streaming handlers
// assert http.Flusher, upgrades need http.Hijacker.
type StatusRecorder struct {
	http.ResponseWriter
	Status int
}

// NewStatusRecorder wraps a writer, the status is 200 until a handler says otherwise.
func NewStatusRecorder(w http.ResponseWriter) *StatusRecorder {
	return &StatusRecorder{ResponseWriter: w, Status: http.StatusOK}
}

// WriteHeader implements http.ResponseWriter.
func (s *StatusRecorder) WriteHeader(status int) {
	s.Status = status
	s.ResponseWriter.WriteHeader(status)
}

// Flush implements http.Flusher.
func (s *StatusRecorder) Flush() {
	_ = http.NewResponseController(s.ResponseWriter).Flush()
}

// Hijack implements http.Hijacker.
func (s *StatusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(s.ResponseWriter).Hijack()
}

// Unwrap lets http.ResponseController reach the real writer.
func (s *StatusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Middleware traces HTTP requests: it continues the trace of an incoming
// traceparent, names the span after the route once it is known, records the
// status. Logs of the request carry its trace id through Logger.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))

		ctx, span := Start(ctx, r.Method+" "+r.URL.Path,
			attribute.String("http.request.method", r.Method),
			attribute.String("url.path", r.URL.Path),
		)

		recorder := NewStatusRecorder(w)
		completed := false

		// Deferred, so a handler that panics (a recoverer sits above) still
		// leaves a span with the route and an error, not one named after the
		// raw path with its ids.
		defer func() {
			status := recorder.Status

			if !completed {
				status = http.StatusInternalServerError
			}

			// The route is known after routing: a name per route, not per id.
			if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePattern() != "" {
				span.SetName(r.Method + " " + rctx.RoutePattern())
				span.SetAttributes(attribute.String("http.route", rctx.RoutePattern()))
			}

			span.SetAttributes(attribute.Int("http.response.status_code", status))

			if status >= http.StatusInternalServerError {
				span.SetStatus(codes.Error, http.StatusText(status))
			}

			span.End()
		}()

		next.ServeHTTP(recorder, r.WithContext(ctx))

		completed = true
	})
}

// Flusher returns a function that flushes the buffered spans with a time limit,
// to be called before the process exits (a deferred call does not run on
// os.Exit).
func Flusher(shutdown func(context.Context) error) func() {
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := shutdown(ctx); err != nil {
			slog.Warn(
				"Failed to flush the traces",
				slog.Any("error", err),
			)
		}
	}
}
