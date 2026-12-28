package command

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/authn/dex"
	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/health"
	"github.com/kleister/kleister-api/pkg/jobs"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/kleister/kleister-api/pkg/queue"
	"github.com/kleister/kleister-api/pkg/router"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/kleister/kleister-api/pkg/tracing"
	"github.com/kleister/kleister-api/pkg/version"
	"github.com/oklog/run"
	"github.com/spf13/cobra"
	"github.com/uptrace/bun/migrate"
)

// cleanupInterval is how often the cleanup job removes what has expired.
const cleanupInterval = 30 * time.Minute

var (
	serverCmd = &cobra.Command{
		Use:   "server",
		Short: "Start integrated server",
		Run:   serverAction,
		Args:  cobra.NoArgs,
	}
)

func init() {
	rootCmd.AddCommand(serverCmd)

	d := config.Defaults()

	flags.Server(serverCmd, d)
	flags.Metrics(serverCmd, d)
	flags.Tracing(serverCmd, d)
	flags.Database(serverCmd, d)
	flags.Auth(serverCmd, d)
	flags.Authz(serverCmd, d)
	flags.Queue(serverCmd, d)
	flags.Upload(serverCmd, d)
	flags.RateLimit(serverCmd, d)
	flags.Scim(serverCmd, d)
	flags.Encrypt(serverCmd, d)
	flags.Admin(serverCmd, d)
	flags.I18n(serverCmd, d)
}

// schemaWait is how long a server waits for the migrations of a job.
var schemaWait = 2 * time.Minute

// schemaStore is what the start path needs to get a current schema.
type schemaStore interface {
	Migrate(ctx context.Context) (*migrate.MigrationGroup, error)
	Pending(ctx context.Context) (int, error)
}

// prepareSchema brings the database schema up to date when migrateOnStart is
// set. Otherwise it never writes the schema, it waits up to wait until a
// migration job has applied every migration and fails when the time is over.
func prepareSchema(ctx context.Context, storage schemaStore, migrateOnStart bool, wait time.Duration) error {
	if migrateOnStart {
		_, err := backoff.Retry(
			ctx,
			func() (bool, error) {
				_, err := storage.Migrate(ctx)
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

		return err
	}

	last := 0

	_, err := backoff.Retry(
		ctx,
		func() (bool, error) {
			pending, err := storage.Pending(ctx)

			if err != nil {
				return false, err
			}

			if pending > 0 {
				last = pending

				return false, fmt.Errorf("%d database migrations are pending", pending)
			}

			return true, nil
		},
		backoff.WithBackOff(backoff.NewExponentialBackOff()),
		backoff.WithMaxElapsedTime(wait),
		backoff.WithNotify(func(_ error, dur time.Duration) {
			slog.Info(
				"Waiting for database migrations",
				slog.Int("pending", last),
				slog.Duration("retry", dur),
			)
		}),
	)

	if err != nil {
		return fmt.Errorf("the database is not migrated, run `kleister-api database migrate` (database.migrate is false): %w", err)
	}

	return nil
}

func serverAction(ccmd *cobra.Command, _ []string) {
	ctx, stop := context.WithCancel(ccmd.Context())
	defer stop()

	checkConfig(cfg)

	shutdownTracing, err := tracing.Setup(
		ctx,
		cfg.Tracing,
		"kleister-api",
		version.String,
	)

	if err != nil {
		common.Fail(err, "Failed to set up tracing")
	}

	flushTracing := tracing.Flusher(shutdownTracing)
	defer flushTracing()

	issuers, err := authn.Issuers(cfg)

	if err != nil {
		common.Fail(err, "Failed to setup identity")
	}

	uploads, err := common.SetupUploads(cfg)

	if err != nil {
		common.Fail(err, "Failed to setup uploads")
	}

	defer func() { _ = uploads.Close() }()

	slog.Info(
		"Preparing uploads",
		uploads.Info()...,
	)

	checker, err := authz.Open(cfg.Authz, cfg.Database.Migrate)

	if err != nil {
		common.Fail(err, "Failed to setup authz")
	}

	defer func() { _ = checker.Close() }()

	broker, err := queue.New(cfg.Queue)

	if err != nil {
		common.Fail(err, "Failed to setup queue")
	}

	defer func() { _ = broker.Close() }()

	registry := metrics.New(
		metrics.WithNamespace("kleister_api"),
		metrics.WithToken(cfg.Metrics.Token),
	)

	storage, err := store.NewStore(
		cfg.Database,
		cfg.Scim,
		cfg.Encrypt,
		uploads,
		checker,
	)

	if err != nil {
		common.Fail(err, "Failed to setup database")
	}

	slog.Info(
		"Preparing database",
		storage.Info()...,
	)

	defer func() { _, _ = storage.Close() }()

	if val, err := backoff.Retry(
		ctx,
		storage.Open,
		backoff.WithBackOff(backoff.NewExponentialBackOff()),
		backoff.WithNotify(func(err error, dur time.Duration) {
			slog.Warn(
				"Database open failed",
				slog.Any("error", err),
				slog.Duration("retry", dur),
			)
		}),
	); err != nil || !val {
		common.Fail(err, "Giving up to connect to db")
	}

	if val, err := backoff.Retry(
		ctx,
		storage.Ping,
		backoff.WithBackOff(backoff.NewExponentialBackOff()),
		backoff.WithNotify(func(err error, dur time.Duration) {
			slog.Warn(
				"Database ping failed",
				slog.Any("error", err),
				slog.Duration("retry", dur),
			)
		}),
	); err != nil || !val {
		common.Fail(err, "Giving up to ping the db")
	}

	if err := prepareSchema(ctx, storage, cfg.Database.Migrate, schemaWait); err != nil {
		common.Fail(err, "Failed to prepare the database schema")
	}

	var (
		embedded     *dex.Embedded
		issuerClient *http.Client
	)

	if cfg.Auth.Mode == config.AuthModeEmbedded {
		embedded, err = dex.New(ctx, cfg, storage.Handle(), dex.Options{Logger: slog.Default()})

		if err != nil {
			common.Fail(err, "Failed to start the embedded identity provider")
		}

		defer embedded.Close()

		issuerClient = embedded.Client()
	}

	identity, err := authn.New(issuers, issuerClient)

	if err != nil {
		common.Fail(err, "Failed to setup identity")
	}

	if cfg.Admin.Create {
		if err := bootstrapAdmin(ccmd.Context(), cfg, storage, localPasswords(cfg, storage), os.Stdout); err != nil {
			slog.Warn(
				"Failed to create admin",
				slog.Any("error", err),
			)
		}
	}

	if cfg.Admin.Demo {
		if err := seedDemo(ccmd.Context(), storage); err != nil {
			common.Fail(err, "Failed to bootstrap demo data")
		}
	}

	registry.Registry.MustRegister(queue.NewDeadLetterMetrics(registry.Namespace, broker))

	gr := run.Group{}
	setupReload(registry, &gr)

	{
		handler, err := router.Server(
			cfg,
			registry,
			identity,
			issuers,
			dexHandler(embedded),
			uploads,
			storage,
			broker,
		)

		if err != nil {
			common.Fail(err, "Failed to set up the routes")
		}

		server := &http.Server{
			Addr:         cfg.Server.Addr,
			Handler:      handler,
			ReadTimeout:  5 * time.Second,
			WriteTimeout: 10 * time.Second,
		}

		gr.Add(func() error {
			slog.Info(
				"Starting application server",
				slog.String("addr", cfg.Server.Addr),
			)

			if cfg.Server.Cert != "" && cfg.Server.Key != "" {
				return server.ListenAndServeTLS(
					cfg.Server.Cert,
					cfg.Server.Key,
				)
			}

			return server.ListenAndServe()
		}, func(reason error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			if err := server.Shutdown(ctx); err != nil {
				slog.Error(
					"Failed to shutdown application gracefully",
					slog.Any("error", err),
				)

				return
			}

			slog.Info(
				"Shutdown application gracefully",
				slog.Any("error", reason),
			)
		})
	}

	{
		server := &http.Server{
			Addr: cfg.Metrics.Addr,
			Handler: router.Metrics(
				cfg,
				registry,
				health.Check{
					Name: "database",
					Fn:   storage.Handle().PingContext,
				},
				health.Check{
					Name: "authz",
					Fn:   checker.Ready,
				},
				health.Check{
					Name: "queue",
					Fn:   broker.Ready,
				},
				health.Check{
					Name: "storage",
					Fn:   uploads.Check,
				},
			),
			ReadTimeout:  5 * time.Second,
			WriteTimeout: 10 * time.Second,
		}

		gr.Add(func() error {
			slog.Info(
				"Starting metrics server",
				slog.String("addr", cfg.Metrics.Addr),
			)

			return server.ListenAndServe()
		}, func(reason error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			if err := server.Shutdown(ctx); err != nil {
				slog.Error(
					"Failed to shutdown metrics gracefully",
					slog.Any("error", err),
				)

				return
			}

			slog.Info(
				"Metrics shutdown gracefully",
				slog.Any("error", reason),
			)
		})
	}

	{
		ctx, cancel := context.WithCancel(context.Background())

		gr.Add(func() error {
			slog.Info(
				"Starting background jobs",
			)

			err := jobs.Run(
				ctx,
				broker,
				jobs.Job{
					Name:  "cleanup",
					Every: cleanupInterval,
					Run:   storage.Tokens.Cleanup,
				},
			)

			slog.Info(
				"Shutdown background jobs",
			)

			return err
		}, func(_ error) {
			cancel()
		})
	}

	{
		stop := make(chan os.Signal, 1)

		gr.Add(func() error {
			signal.Notify(stop, os.Interrupt)

			<-stop

			return nil
		}, func(_ error) {
			close(stop)
		})
	}

	if err := gr.Run(); err != nil {
		os.Exit(1)
	}
}
