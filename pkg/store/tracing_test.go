package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// Queries are spans of the trace they run in, with the query as written and
// never with the values bound to it.
func TestQueriesBecomeSpansWithoutTheirValues(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()

	otel.SetTracerProvider(sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(recorder),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	storage := newDemoStore(t)

	_, err := storage.Handle().ExecContext(context.Background(), "SELECT 1 WHERE 'a' = ?", "topsecret")
	require.NoError(t, err)

	var statements []string

	for _, span := range recorder.Ended() {
		for _, attr := range span.Attributes() {
			if attr.Key == "db.statement" || attr.Key == "db.query.text" {
				statements = append(statements, attr.Value.AsString())
			}
		}
	}

	require.NotEmpty(t, statements, "the queries are spans")

	for _, statement := range statements {
		require.NotContains(t, statement, "topsecret")
	}
}
