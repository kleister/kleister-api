package command

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"

	"github.com/cenkalti/backoff/v7"
	"github.com/kleister/kleister-api/pkg/store"
	"github.com/spf13/cobra"
)

var (
	dbCmd = &cobra.Command{
		Use:   "database",
		Short: "Database migrations",
		Args:  cobra.NoArgs,
	}

	dbCleanupCmd = &cobra.Command{
		Use:   "cleanup",
		Short: "Cleanup expired content",
		Run:   dbCleanupAction,
		Args:  cobra.NoArgs,
	}

	dbMigrateCmd = &cobra.Command{
		Use:   "migrate",
		Short: "Execute migrations",
		Run:   dbMigrateAction,
		Args:  cobra.NoArgs,
	}

	dbRollbackCmd = &cobra.Command{
		Use:   "rollback",
		Short: "Rollback migrations",
		Run:   dbRollbackAction,
		Args:  cobra.NoArgs,
	}

	dbLockCmd = &cobra.Command{
		Use:   "lock",
		Short: "Lock migrations",
		Run:   dbLockAction,
		Args:  cobra.NoArgs,
	}

	dbUnlockCmd = &cobra.Command{
		Use:   "unlock",
		Short: "Unlock migrations",
		Run:   dbUnlockAction,
		Args:  cobra.NoArgs,
	}

	dbStatusCmd = &cobra.Command{
		Use:   "status",
		Short: "Status of migrations",
		Run:   dbStatusAction,
		Args:  cobra.NoArgs,
	}

	dbDemoCmd = &cobra.Command{
		Use:   "demo",
		Short: "Bootstrap demo data",
		Run:   dbDemoAction,
		Args:  cobra.NoArgs,
	}

	dbCreateCmd = &cobra.Command{
		Use:   "create",
		Short: "Create new migration",
		Run:   dbCreateAction,
	}
)

func init() {
	rootCmd.AddCommand(dbCmd)

	dbCmd.AddCommand(dbCleanupCmd)
	dbCmd.AddCommand(dbMigrateCmd)
	dbCmd.AddCommand(dbRollbackCmd)
	dbCmd.AddCommand(dbLockCmd)
	dbCmd.AddCommand(dbUnlockCmd)
	dbCmd.AddCommand(dbStatusCmd)
	dbCmd.AddCommand(dbCreateCmd)
	dbCmd.AddCommand(dbDemoCmd)

	flags.Database(dbCmd, config.Defaults())
}

func dbCleanupAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	if err := storage.Users.CleanupRedirectTokens(
		context.Background(),
	); err != nil {
		slog.Error(
			"Failed to cleanup redirect tokens",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	slog.Info(
		"Finished cleanup task",
	)
}

func dbMigrateAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	group, err := storage.Migrate(ccmd.Context())

	if err != nil {
		slog.Error(
			"Failed to migrate database",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	if group.IsZero() {
		slog.Info(
			"Noting to migrate",
		)
	} else {
		slog.Debug(
			"Finished migrate",
		)
	}
}

func dbRollbackAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	group, err := storage.Rollback(ccmd.Context())

	if err != nil {
		slog.Error(
			"Failed to rollback database",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	if group.IsZero() {
		slog.Info(
			"Noting to rollback",
		)
	} else {
		slog.Debug(
			"Finished rollback",
		)
	}
}

func dbLockAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	migrator, err := storage.Migrator(
		ccmd.Context(),
	)

	if err != nil {
		slog.Error(
			"Failed to init migrator",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	if err := migrator.Lock(ccmd.Context()); err != nil {
		slog.Error(
			"Failed to lock database",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	slog.Debug(
		"Finished locking",
	)
}

func dbUnlockAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	migrator, err := storage.Migrator(
		ccmd.Context(),
	)

	if err != nil {
		slog.Error(
			"Failed to init migrator",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	if err := migrator.Unlock(ccmd.Context()); err != nil {
		slog.Error(
			"Failed to unlock database",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	slog.Debug(
		"Finished unlocking",
	)
}

func dbStatusAction(ccmd *cobra.Command, _ []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	migrator, err := storage.Migrator(
		ccmd.Context(),
	)

	if err != nil {
		slog.Error(
			"Failed to init migrator",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	m, err := migrator.MigrationsWithStatus(
		ccmd.Context(),
	)

	if err != nil {
		slog.Error(
			"Failed to check migrations",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	pending := []string{}

	for _, row := range m.Unapplied() {
		pending = append(pending, row.String())
	}

	applied := []string{}

	for _, row := range m.Applied() {
		applied = append(applied, row.String())
	}

	slog.Info(
		"Migrations",
		slog.Any("pending", pending),
		slog.Any("applied", applied),
	)
}

func dbDemoAction(ccmd *cobra.Command, _ []string) {
	checker, err := authz.New(cfg.Authz)

	if err != nil {
		slog.Error(
			"Failed to setup authz",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	defer func() { _ = checker.Close() }()

	storage := prepareStorageWith(ccmd.Context(), checker)
	defer func() { _, _ = storage.Close() }()

	if _, err := storage.Migrate(ccmd.Context()); err != nil {
		slog.Error(
			"Failed to migrate database",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	if err := seedDemo(ccmd.Context(), storage); err != nil {
		slog.Error(
			"Failed to bootstrap demo data",
			slog.Any("error", err),
		)

		os.Exit(1)
	}
}

// seedDemo ensures the configured admin exists and bootstraps the demo data
// on its behalf, leaving existing demo data untouched.
func seedDemo(ctx context.Context, storage *store.Store) error {
	username, err := config.Value(cfg.Admin.Username)

	if err != nil {
		return err
	}

	password, err := config.Value(cfg.Admin.Password)

	if err != nil {
		return err
	}

	email, err := config.Value(cfg.Admin.Email)

	if err != nil {
		return err
	}

	admin, err := storage.Users.Show(ctx, username)

	if errors.Is(err, store.ErrUserNotFound) {
		if err := storage.Admin(username, password, email, config.PasswordPolicyEnforce); err != nil {
			return err
		}

		admin, err = storage.Users.Show(ctx, username)
	}

	if err != nil {
		return err
	}

	if err := storage.Demo(ctx, admin); err != nil {
		if errors.Is(err, store.ErrDemoExists) {
			slog.Info(
				"Demo data already exists",
			)

			return nil
		}

		return err
	}

	slog.Info(
		"Demo data successfully stored",
		slog.String("password", store.DemoPassword),
	)

	return nil
}

func dbCreateAction(ccmd *cobra.Command, args []string) {
	storage := prepareStorage(ccmd.Context())
	defer func() { _, _ = storage.Close() }()

	migrator, err := storage.Migrator(
		ccmd.Context(),
	)

	if err != nil {
		slog.Error(
			"Failed to init migrator",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	m, err := migrator.CreateGoMigration(
		ccmd.Context(),
		strings.Join(
			args,
			"_",
		),
	)

	if err != nil {
		slog.Error(
			"Failed to generate migration",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	slog.Info(
		"Finished generating",
		slog.String("name", m.Name),
		slog.String("path", m.Path),
	)
}

func prepareStorage(ctx context.Context) *store.Store {
	// These database maintenance subcommands (migrate/rollback/lock/unlock/
	// status/cleanup) never touch authorization checks or dispatch a job, so
	// a nil checker is safe here and avoids bootstrapping an authz
	// or queue backend just for them.
	return prepareStorageWith(ctx, nil)
}

func prepareStorageWith(ctx context.Context, checker authz.Checker) *store.Store {
	storage, err := store.NewStore(
		cfg.Database,
		cfg.Scim,
		cfg.Encrypt,
		nil,
		checker,
	)

	if err != nil {
		common.Fail(err, "Failed to setup database")
	}

	slog.Info(
		"Preparing database",
		storage.Info()...,
	)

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

	return storage
}
