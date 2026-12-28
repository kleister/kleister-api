package tracing_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/tracing"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// record installs a tracer provider that keeps the finished spans.
func record(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()

	// Setup installs the propagator, the recorder replaces the provider.
	_, err := tracing.Setup(context.Background(), config.Tracing{SampleRatio: 1}, "test", "0.0.0")
	require.NoError(t, err)

	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder), sdktrace.WithSampler(sdktrace.AlwaysSample()))

	otel.SetTracerProvider(provider)

	return recorder
}

func TestSetupRejectsAnInvalidSampleRatioAndWorksWithoutAnEndpoint(t *testing.T) {
	_, err := tracing.Setup(context.Background(), config.Tracing{SampleRatio: 2}, "test", "1")
	require.Error(t, err)

	shutdown, err := tracing.Setup(context.Background(), config.Tracing{SampleRatio: 1}, "test", "1")
	require.NoError(t, err)

	// Nothing is exported, the context still exists and travels.
	ctx, span := tracing.Start(context.Background(), "work")
	defer span.End()

	carrier := map[string]string{}
	tracing.Inject(ctx, carrier)

	assert.NotEmpty(t, carrier[tracing.HeaderTraceParent])
	assert.NotEmpty(t, tracing.TraceID(ctx))
	assert.NoError(t, shutdown(context.Background()))
}

func TestTheContextSurvivesAHeaderRoundTrip(t *testing.T) {
	record(t)

	ctx, span := tracing.Start(context.Background(), "origin")
	defer span.End()

	carrier := map[string]string{}
	tracing.Inject(ctx, carrier)

	continued := tracing.Extract(context.Background(), func(key string) string { return carrier[key] })

	assert.Equal(t, tracing.TraceID(ctx), tracing.TraceID(continued))

	// Without a context there is nothing to carry.
	empty := map[string]string{}
	tracing.Inject(context.Background(), empty)
	assert.Empty(t, empty)

	// InjectMissing keeps what a caller set.
	preset := map[string]string{tracing.HeaderTraceParent: "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"}
	tracing.InjectMissing(ctx, preset)
	assert.Equal(t, "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", preset[tracing.HeaderTraceParent])

	assert.Empty(t, tracing.TraceID(context.Background()))
}

func TestTheMiddlewareContinuesTheCallersTraceNamesTheRouteAndMarksErrors(t *testing.T) {
	recorder := record(t)

	mux := chi.NewRouter()
	mux.Use(tracing.Middleware)
	mux.Get("/clusters/{cluster_id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Get("/broken", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })

	request := httptest.NewRequest(http.MethodGet, "/clusters/abc", nil)
	request.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")

	mux.ServeHTTP(httptest.NewRecorder(), request)
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/broken", nil))

	spans := recorder.Ended()
	require.Len(t, spans, 2)

	assert.Equal(t, "GET /clusters/{cluster_id}", spans[0].Name(), "named after the route, not the id")
	assert.Equal(t, "0af7651916cd43dd8448eb211c80319c", spans[0].SpanContext().TraceID().String(), "the caller's trace")
	assert.Equal(t, "b7ad6b7169203331", spans[0].Parent().SpanID().String())
	assert.Equal(t, "Unset", spans[0].Status().Code.String())

	assert.Equal(t, "Error", spans[1].Status().Code.String(), "a server error marks the span")
	assert.NotEqual(t, spans[0].SpanContext().TraceID(), spans[1].SpanContext().TraceID(), "a request without context starts a trace")
}

func TestTheRecorderKeepsTheOptionalInterfacesOfTheWriter(t *testing.T) {
	record(t)

	var flusher, hijacker bool

	handler := tracing.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, flusher = w.(http.Flusher)
		_, hijacker = w.(http.Hijacker)

		w.(http.Flusher).Flush()
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/stream", nil))

	assert.True(t, flusher, "a streaming handler under the middleware can still flush")
	assert.True(t, hijacker)
	assert.True(t, recorder.Flushed)
}

func TestAPanickingHandlerLeavesAnErrorSpanNamedAfterTheRoute(t *testing.T) {
	recorder := record(t)

	mux := chi.NewRouter()
	mux.Use(tracing.Middleware)
	mux.Get("/clusters/{cluster_id}", func(http.ResponseWriter, *http.Request) { panic("boom") })

	assert.Panics(t, func() {
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/clusters/abc", nil))
	})

	spans := recorder.Ended()
	require.Len(t, spans, 1, "the span is ended")

	assert.Equal(t, "GET /clusters/{cluster_id}", spans[0].Name(), "not the raw path with its ids")
	assert.Equal(t, "Error", spans[0].Status().Code.String(), "a failed request does not look successful")
}

func TestFlusherFlushesWithATimeLimit(t *testing.T) {
	called := false

	tracing.Flusher(func(ctx context.Context) error {
		_, hasDeadline := ctx.Deadline()
		called = hasDeadline

		return nil
	})()

	assert.True(t, called)
}

func TestTheSampleRatioFollowsASetting(t *testing.T) {
	previous := config.DefaultTracingSampleRatio
	t.Cleanup(func() { tracing.SetSampleRatio(previous) })

	_, err := tracing.Setup(context.Background(), config.Tracing{SampleRatio: 0}, "test", "0.0.0")
	require.NoError(t, err)

	sampled := func() bool {
		_, span := otel.Tracer("test").Start(context.Background(), "probe")
		defer span.End()

		return span.SpanContext().IsSampled()
	}

	assert.False(t, sampled(), "nothing is sampled at ratio 0")

	tracing.SetSampleRatio(1)
	assert.True(t, sampled(), "everything is at ratio 1")

	tracing.SetSampleRatio(2)
	assert.True(t, sampled(), "a ratio outside of 0 to 1 is ignored")
}

func TestLoggerCarriesTheTraceIdOfTheContext(t *testing.T) {
	record(t)

	var out bytes.Buffer

	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))

	tracing.Logger(context.Background()).Info("without a trace")
	assert.NotContains(t, out.String(), "trace_id")

	ctx, span := tracing.Start(context.Background(), "work")
	defer span.End()

	tracing.Logger(ctx).Info("with a trace")
	assert.Contains(t, out.String(), `"trace_id":"`+tracing.TraceID(ctx)+`"`)
}
