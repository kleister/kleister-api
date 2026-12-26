package command

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/kleister/kleister-api/pkg/authn"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/kleister/kleister-api/pkg/router"
	"github.com/kleister/kleister-api/pkg/secret"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/oklog/run"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
)

// cleanupInterval is how often the built-in worker removes what has expired.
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

func serverAction(ccmd *cobra.Command, _ []string) {
	checkConfig()

	identity, err := authn.New(
		authn.WithProviders(cfg.Auth.Providers),
	)

	if err != nil {
		log.Fatal().
			Err(err).
			Msg("Failed to setup identity")

		os.Exit(1)
	}

	uploads, err := setupUploads(cfg)

	if err != nil {
		log.Fatal().
			Err(err).
			Msg("Failed to setup uploads")

		os.Exit(1)
	}

	log.Info().
		Fields(uploads.Info()).
		Msg("Preparing uploads")

	defer func() { _ = uploads.Close() }()

	checker, err := setupAuthz(cfg)

	if err != nil {
		log.Fatal().
			Err(err).
			Msg("Failed to setup authorization")

		os.Exit(1)
	}

	defer func() { _ = checker.Close() }()

	storage, err := store.NewStore(
		cfg.Database,
		cfg.Scim,
		uploads,
		checker,
	)

	if err != nil {
		log.Fatal().
			Err(err).
			Msg("Failed to setup database")

		os.Exit(1)
	}

	log.Info().
		Fields(storage.Info()).
		Msg("Preparing database")

	defer func() { _, _ = storage.Close() }()

	if val, err := backoff.Retry(
		ccmd.Context(),
		storage.Open,
		backoff.WithBackOff(backoff.NewExponentialBackOff()),
		backoff.WithNotify(func(err error, dur time.Duration) {
			log.Warn().
				Err(err).
				Dur("retry", dur).
				Msg("Database open failed")
		}),
	); err != nil || !val {
		log.Fatal().
			Err(err).
			Msg("Giving up to connect to db")

		os.Exit(1)
	}

	if val, err := backoff.Retry(
		ccmd.Context(),
		storage.Ping,
		backoff.WithBackOff(backoff.NewExponentialBackOff()),
		backoff.WithNotify(func(err error, dur time.Duration) {
			log.Warn().
				Err(err).
				Dur("retry", dur).
				Msg("Database ping failed")
		}),
	); err != nil || !val {
		log.Fatal().
			Err(err).
			Msg("Giving up to ping the db")

		os.Exit(1)
	}

	if _, err := storage.Migrate(ccmd.Context()); err != nil {
		log.Fatal().
			Err(err).
			Msg("Failed to migrate database")
	}

	if cfg.Admin.Create {
		username := cfg.Admin.Username

		password := cfg.Admin.Password

		if password == "" {
			password = secret.Generate(24)

			log.Warn().
				Str("username", username).
				Str("password", password).
				Msg("No admin password configured, generated a random one, it is shown only once")
		}

		email := cfg.Admin.Email

		if err := storage.Admin(
			username,
			password,
			email,
		); err != nil {
			log.Warn().
				Err(err).
				Str("username", username).
				Str("email", email).
				Msg("Failed to create admin")
		} else {
			log.Info().
				Str("username", username).
				Str("email", email).
				Msg("Admin successfully stored")
		}
	}

	token := cfg.Metrics.Token

	registry := metrics.New(
		metrics.WithNamespace("kleister_api"),
		metrics.WithToken(token),
	)

	gr := run.Group{}

	setupReload(registry, &gr)

	{
		server := &http.Server{
			Addr: cfg.Server.Addr,
			Handler: router.Server(
				cfg,
				registry,
				identity,
				uploads,
				storage,
			),
			ReadTimeout:  5 * time.Second,
			WriteTimeout: 10 * time.Second,
		}

		gr.Add(func() error {
			log.Info().
				Str("addr", cfg.Server.Addr).
				Msg("Starting application server")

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
				log.Error().
					Err(err).
					Msg("Failed to shutdown application gracefully")

				return
			}

			log.Info().
				Err(reason).
				Msg("Shutdown application gracefully")
		})
	}

	{
		server := &http.Server{
			Addr: cfg.Metrics.Addr,
			Handler: router.Metrics(
				cfg,
				registry,
			),
			ReadTimeout:  5 * time.Second,
			WriteTimeout: 10 * time.Second,
		}

		gr.Add(func() error {
			log.Info().
				Str("addr", cfg.Metrics.Addr).
				Msg("Starting metrics server")

			return server.ListenAndServe()
		}, func(reason error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			if err := server.Shutdown(ctx); err != nil {
				log.Error().
					Err(err).
					Msg("Failed to shutdown metrics gracefully")

				return
			}

			log.Info().
				Err(reason).
				Msg("Metrics shutdown gracefully")
		})
	}

	ticker := time.NewTicker(cleanupInterval)
	stop := make(chan struct{})

	gr.Add(func() error {
		defer ticker.Stop()

		log.Info().
			Str("interval", cleanupInterval.String()).
			Msg("Starting periodic cleanup")

		for {
			select {
			case <-ticker.C:
				log.Debug().
					Msg("Running periodic cleanup")

				if err := storage.Users.CleanupRedirectTokens(
					context.Background(),
				); err != nil {
					log.Error().
						Err(err).
						Msg("Failed to cleanup redirect tokens")
				}
			case <-stop:
				log.Info().
					Msg("Shutdown periodic cleanup")

				return nil
			}
		}
	}, func(_ error) {
		close(stop)
	})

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
