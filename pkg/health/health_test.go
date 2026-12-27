package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

func ok(context.Context) error { return nil }

func TestLiveChecksNothing(t *testing.T) {
	rec := httptest.NewRecorder()

	Live()(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	require.Equal(t, http.StatusOK, rec.Code)
}

func TestReadyListsEveryCheck(t *testing.T) {
	rec := httptest.NewRecorder()

	Ready(Check{Name: "database", Fn: ok})(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "OK\ndatabase: ok", rec.Body.String())
}

// A broken dependency is reported but does not take the pod out of the
// Service, all replicas would fail together.
func TestReadyReportsFailingChecksAndStaysAvailable(t *testing.T) {
	rec := httptest.NewRecorder()

	Ready(
		Check{Name: "queue", Fn: func(context.Context) error { return errors.New("not connected") }},
		Check{Name: "database", Fn: ok},
		Check{Name: "storage", Fn: func(context.Context) error { return errors.New("denied") }},
	)(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "Degraded\ndatabase: ok\nqueue: failing: not connected\nstorage: failing: denied", rec.Body.String())
}

func TestRunGivesUpOnHangingChecks(t *testing.T) {
	release := make(chan struct{})
	defer close(release)

	start := time.Now()

	failures := Run(context.Background(), 50*time.Millisecond, []Check{
		{Name: "storage", Fn: func(context.Context) error {
			<-release

			return nil
		}},
	})

	require.Less(t, time.Since(start), time.Second)
	require.Len(t, failures, 1)
	require.ErrorIs(t, failures[0].Err, context.DeadlineExceeded)
}

func TestCollectorExposesEveryCheck(t *testing.T) {
	registry := prometheus.NewRegistry()

	registry.MustRegister(NewCollector(
		"app",
		Check{Name: "database", Fn: ok},
		Check{Name: "queue", Fn: func(context.Context) error { return errors.New("gone") }},
	))

	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(`
# HELP app_dependency_up Whether a dependency of the process is usable, 1 for yes and 0 for no.
# TYPE app_dependency_up gauge
app_dependency_up{name="database"} 1
app_dependency_up{name="queue"} 0
`)))
}
