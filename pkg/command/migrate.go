package command

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/cenkalti/backoff/v7"
)

const (
	// migrationWait is how long the start waits for the migrations, the ones
	// it applies itself or the ones of a job it waits for.
	migrationWait = 2 * time.Minute

	// migrationPoll is how often a start looks again for pending migrations.
	migrationPoll = 2 * time.Second
)

// migrator is what the start needs of the store to prepare the schema.
type migrator interface {
	Migrate(ctx context.Context) error
	Pending(ctx context.Context) (int, error)
}

// prepareSchema applies the pending migrations with database.migrate and
// otherwise never writes the schema: it waits until the migrations that a job
// applies are all there and gives up after the given time.
func prepareSchema(ctx context.Context, m migrator, apply bool, wait, poll time.Duration) error {
	if apply {
		_, err := backoff.Retry(
			ctx,
			func() (bool, error) {
				err := m.Migrate(ctx)

				return err == nil, err
			},
			backoff.WithBackOff(backoff.NewExponentialBackOff()),
			backoff.WithMaxElapsedTime(wait),
			backoff.WithNotify(func(err error, dur time.Duration) {
				slog.Warn(
					"Database migration failed",
					slog.Any("error", err),
					slog.Duration("retry", dur),
				)
			}),
		)

		if err != nil {
			return fmt.Errorf("failed to migrate database: %w", err)
		}

		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	for {
		pending, err := m.Pending(ctx)

		if err == nil && pending == 0 {
			return nil
		}

		slog.Info(
			"Waiting for database migrations",
			slog.Int("pending", pending),
			slog.Any("error", err),
		)

		select {
		case <-ctx.Done():
			return fmt.Errorf(
				"database has %d pending migrations, run `%s database migrate`: %w",
				pending,
				rootCmd.Name(),
				timeoutOr(ctx, err),
			)
		case <-time.After(poll):
		}
	}
}

func timeoutOr(ctx context.Context, err error) error {
	if err != nil {
		return err
	}

	return ctx.Err()
}

// storeMigrator adapts the store to the migrator the start needs.
type storeMigrator struct {
	migrate func(context.Context) error
	pending func(context.Context) (int, error)
}

func (s storeMigrator) Migrate(ctx context.Context) error {
	return s.migrate(ctx)
}

func (s storeMigrator) Pending(ctx context.Context) (int, error) {
	return s.pending(ctx)
}
