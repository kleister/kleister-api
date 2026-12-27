// Package jobs runs the periodic background work of the server, a cleanup
// for example, on the durable queue: every replica asks for the job when it
// is due, the queue keeps it once, and exactly one worker of all replicas
// works it. Work that belongs to a domain, like the execution of a job by a
// runner, does not go through here.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/kleister/kleister-api/pkg/queue"
)

// Job is a piece of background work that is due every interval.
type Job struct {
	// Name is the name of the durable queue of the job.
	Name string

	// Every says how often the job is due, across all replicas.
	Every time.Duration

	// Run does the work. It has to be idempotent: a job that fails or whose
	// worker dies is run again.
	Run func(ctx context.Context) error
}

// Run starts the workers of the jobs and asks the queue for them whenever one
// is due, until ctx is done.
func Run(ctx context.Context, broker queue.Broker, jobs ...Job) error {
	var stops []func() error

	defer func() {
		for _, stop := range stops {
			_ = stop()
		}
	}()

	for _, job := range jobs {
		if job.Every <= 0 {
			return fmt.Errorf("job %s needs an interval", job.Name)
		}

		stop, err := broker.Work(ctx, job.Name, func(ctx context.Context, _ []byte) error {
			slog.Debug(
				"Running job",
				slog.String("job", job.Name),
			)

			return job.Run(ctx)
		})

		if err != nil {
			return err
		}

		stops = append(stops, stop)

		go ask(ctx, broker, job)
	}

	<-ctx.Done()

	return nil
}

// ask enqueues the job for the current period. The id of the job holds the
// period, so replicas that ask for the same one, however often, get a single
// job. The period is asked twice per interval to not miss one when the
// replicas tick at different moments.
func ask(ctx context.Context, broker queue.Broker, job Job) {
	ticker := time.NewTicker(job.Every / 2)
	defer ticker.Stop()

	for {
		period := time.Now().UnixNano() / int64(job.Every)

		if err := broker.Enqueue(ctx, job.Name, fmt.Sprintf("%s-%d", job.Name, period), nil); err != nil && ctx.Err() == nil {
			slog.Error(
				"Failed to enqueue job",
				slog.Any("error", err),
				slog.String("job", job.Name),
			)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
