package authz

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	// Registers the mysql driver the migration lock is taken with.
	_ "github.com/go-sql-driver/mysql"
	"github.com/uptrace/bun/driver/pgdriver"
)

const (
	// migrationLockWait is how long a server waits for another one that
	// migrates the shared datastore right now.
	migrationLockWait = 60 * time.Second

	// migrationLockPoll is how often a waiting server tries to get the lock.
	migrationLockPoll = 250 * time.Millisecond

	postgresMigrationLock int64 = 7081726354
	mysqlMigrationLock          = storeName + "_authz_migration"
)

// lockMigration serializes the migration of a datastore that is shared by
// multiple servers. They commonly start at the same time, and the migrations
// of OpenFGA fail when they run concurrently. The returned function releases
// the lock. Sqlite files are private to a server, so there is nothing to
// lock.
//
// The lock is only ever tried, never waited for inside of the database. A
// statement that blocks keeps a snapshot open, and the migrations create
// indexes concurrently, which wait for all open snapshots, so the one holding
// the lock and the one waiting for it would wait for each other forever.
func lockMigration(ctx context.Context, engine, uri string) (func(), error) {
	switch engine {
	case "postgres":
		return lockSQL(
			ctx,
			sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(uri))),
			fmt.Sprintf("SELECT pg_try_advisory_lock(%d)", postgresMigrationLock),
			fmt.Sprintf("SELECT pg_advisory_unlock(%d)", postgresMigrationLock),
		)
	case "mysql":
		db, err := sql.Open("mysql", uri)

		if err != nil {
			return nil, err
		}

		return lockSQL(
			ctx,
			db,
			fmt.Sprintf("SELECT GET_LOCK('%s', 0)", mysqlMigrationLock),
			fmt.Sprintf("SELECT RELEASE_LOCK('%s')", mysqlMigrationLock),
		)
	default:
		return func() {}, nil
	}
}

// lockSQL takes a lock that belongs to a database connection, it ends with
// the connection even if the release is never reached. try is a statement
// that answers whether it got the lock.
func lockSQL(ctx context.Context, db *sql.DB, try, unlock string) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, migrationLockWait)
	defer cancel()

	conn, err := db.Conn(ctx)

	if err != nil {
		_ = db.Close()

		return nil, fmt.Errorf("failed to connect for the migration lock: %w", err)
	}

	fail := func(err error) (func(), error) {
		_ = conn.Close()
		_ = db.Close()

		return nil, err
	}

	for {
		var locked sql.NullBool

		if err := conn.QueryRowContext(ctx, try).Scan(&locked); err != nil {
			return fail(fmt.Errorf("failed to take the migration lock: %w", err))
		}

		if locked.Valid && locked.Bool {
			break
		}

		select {
		case <-ctx.Done():
			return fail(fmt.Errorf("gave up waiting for the migration lock: %w", ctx.Err()))
		case <-time.After(migrationLockPoll):
		}
	}

	return func() {
		_, _ = conn.ExecContext(context.Background(), unlock)
		_ = conn.Close()
		_ = db.Close()
	}, nil
}
