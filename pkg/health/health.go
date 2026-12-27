package health

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultTimeout bounds every single check, so one hanging dependency can't
// stall the readiness probe.
const DefaultTimeout = 2 * time.Second

// Check verifies one dependency, a nil error means it is usable.
type Check struct {
	Name string
	Fn   func(context.Context) error
}

// Failure names a dependency that is not usable and why.
type Failure struct {
	Name string
	Err  error
}

// Run executes all checks in parallel and returns the failing ones sorted by
// name. Each check gets timeout to complete.
func Run(ctx context.Context, timeout time.Duration, checks []Check) []Failure {
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		failures []Failure
	)

	for _, check := range checks {
		wg.Add(1)

		go func() {
			defer wg.Done()

			cctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()

			done := make(chan error, 1)

			// Not every dependency honors the context, so the result is
			// awaited next to the deadline instead of only after the check.
			go func() {
				done <- check.Fn(cctx)
			}()

			var err error

			select {
			case err = <-done:
			case <-cctx.Done():
				err = cctx.Err()
			}

			if err != nil {
				mu.Lock()
				failures = append(failures, Failure{Name: check.Name, Err: err})
				mu.Unlock()
			}
		}()
	}

	wg.Wait()

	sort.Slice(failures, func(i, j int) bool {
		return failures[i].Name < failures[j].Name
	})

	return failures
}

// Live is the handler for the liveness probe. It deliberately checks no
// dependency, otherwise an outage of the database would get every instance
// restarted instead of just taken out of rotation.
func Live() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, http.StatusText(http.StatusOK))
	}
}

// Ready is the handler for the readiness probe. It always answers 200 while
// the process serves requests and lists every check with its state, so a
// dependency that is down shows up in the body (and for whoever looks at the
// endpoint) without taking the pod out of the Service: when the database, the
// queue or the storage hiccups, every replica would fail the check at the
// same time and the whole application, including everything that does not
// need the dependency, would be unreachable. A request that needs the broken
// dependency fails on its own.
func Ready(checks ...Check) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		failures := Run(r.Context(), DefaultTimeout, checks)

		failed := make(map[string]error, len(failures))

		for _, failure := range failures {
			failed[failure.Name] = failure.Err
		}

		names := make([]string, 0, len(checks))

		for _, check := range checks {
			names = append(names, check.Name)
		}

		sort.Strings(names)

		lines := make([]string, 0, len(names)+1)

		if len(failures) == 0 {
			lines = append(lines, http.StatusText(http.StatusOK))
		} else {
			lines = append(lines, "Degraded")
		}

		for _, name := range names {
			if err, ok := failed[name]; ok {
				lines = append(lines, fmt.Sprintf("%s: failing: %s", name, err))
			} else {
				lines = append(lines, fmt.Sprintf("%s: ok", name))
			}
		}

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, strings.Join(lines, "\n"))
	}
}
