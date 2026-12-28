package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/migrations"
	"github.com/kleister/kleister-api/pkg/model"
	"github.com/kleister/kleister-api/pkg/upload"
	"github.com/lrstanley/go-queryparser/v3"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/mysqldialect"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"github.com/uptrace/bun/driver/pgdriver"
	"github.com/uptrace/bun/driver/sqliteshim"
	"github.com/uptrace/bun/extra/bunotel"
	"github.com/uptrace/bun/extra/bunslog"
	"github.com/uptrace/bun/migrate"

	// generally import the mysql driver.
	_ "github.com/go-sql-driver/mysql"
)

var (
	// ErrUnknownDriver defines a named error for unknown store drivers.
	ErrUnknownDriver = fmt.Errorf("unknown database driver")
)

// Store provides the general database abstraction layer.
type Store struct {
	scim    config.Scim
	encrypt config.Encrypt
	upload  upload.Upload

	driver          string
	username        string
	password        string
	host            string
	port            string
	database        string
	meta            url.Values
	maxOpenConns    int
	maxIdleConns    int
	connMaxLifetime time.Duration
	handle          *bun.DB
	principal       *model.User
	authz           authz.Checker

	Minecraft *Minecraft
	Forge     *Forge
	Neoforge  *Neoforge
	Quilt     *Quilt
	Fabric    *Fabric
	Auth      *Auth
	Mods      *Mods
	Versions  *Versions
	Packs     *Packs
	Builds    *Builds
	Groups    *Groups
	Users     *Users

	Tokens *Tokens
}

// Handle returns a database handle.
func (s *Store) Handle() *bun.DB {
	return s.handle
}

// WithPrincipal returns a view of the store acting on behalf of the given
// user. The original store is left untouched, so it is safe to call it for
// every request concurrently, whatever is done with the store it was called
// on has no principal. The view shares the database connection.
func (s *Store) WithPrincipal(principal *model.User) *Store {
	view := *s
	view.principal = principal
	view.bind()

	return &view
}

// bind points all domain stores to this store.
func (s *Store) bind() {
	s.Minecraft = &Minecraft{client: s}
	s.Forge = &Forge{client: s}
	s.Neoforge = &Neoforge{client: s}
	s.Quilt = &Quilt{client: s}
	s.Fabric = &Fabric{client: s}
	s.Auth = &Auth{client: s}
	s.Mods = &Mods{client: s}
	s.Versions = &Versions{client: s}
	s.Packs = &Packs{client: s}
	s.Builds = &Builds{client: s}
	s.Groups = &Groups{client: s}
	s.Users = &Users{client: s}
	s.Tokens = &Tokens{client: s}
}

// Authz returns the authorization checker.
func (s *Store) Authz() authz.Checker {
	return s.authz
}

// searchCut strips the same characters as queryparser.DefaultCut but keeps
// the asterisk so it can still be used as a wildcard marker for SQL LIKE
// queries.
func searchCut(r rune) bool {
	return r != '*' && queryparser.DefaultCut(r)
}

// SearchQuery builds a query for search terms.
func (s *Store) SearchQuery(q *bun.SelectQuery, term string) *bun.SelectQuery {
	opts := queryparser.Options{
		CutFn: searchCut,
		Allowed: []string{
			"slug",
			"name",
		},
	}

	parser := queryparser.New(
		term,
		opts,
	).Parse()

	for _, name := range opts.Allowed {
		if parser.Has(name) {
			q = q.Where(
				"? LIKE ?",
				bun.Ident(name),
				strings.Join(
					[]string{
						"%",
						strings.ReplaceAll(
							parser.GetOne(name),
							"*",
							"%",
						),
						"%",
					},
					"",
				),
			)
		}
	}

	return q
}

// Admin creates an initial admin user within the database.
func (s *Store) Admin(username, email string) error {
	ctx := context.Background()
	admin := &model.User{}

	if err := s.handle.NewSelect().
		Model(admin).
		Where("username = ?", username).
		Scan(ctx); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to check admin: %w", err)
	}

	admin.Username = username
	admin.Email = email
	admin.Active = true
	admin.Admin = true

	if admin.Fullname == "" {
		admin.Fullname = "Admin"
	}

	if admin.ID == "" {
		if _, err := s.handle.NewInsert().
			Model(admin).
			Exec(ctx); err != nil {
			return fmt.Errorf("failed to create admin: %w", err)
		}

		return nil
	}

	if _, err := s.handle.NewUpdate().
		Model(admin).
		Where("username = ?", username).
		Exec(ctx); err != nil {
		return fmt.Errorf("failed to update admin: %w", err)
	}

	return nil
}

// Info returns some basic db informations.
func (s *Store) Info() []any {
	result := []any{
		slog.String("driver", s.driver),
		slog.String("database", s.database),
	}

	if s.host != "" {
		result = append(
			result,
			slog.String("host", s.host),
		)
	}

	if s.port != "" {
		result = append(
			result,
			slog.String("port", s.port),
		)
	}

	if s.username != "" {
		result = append(
			result,
			slog.String("username", s.username),
		)
	}

	return result
}

// Prepare is preparing some database behavior.
func (s *Store) Prepare() error {
	switch s.driver {
	case "mysql", "mariadb":
		s.handle.SetMaxOpenConns(s.maxOpenConns)
		s.handle.SetMaxIdleConns(s.maxIdleConns)
		s.handle.SetConnMaxLifetime(s.connMaxLifetime)
	case "postgres", "postgresql":
		s.handle.SetMaxOpenConns(s.maxOpenConns)
		s.handle.SetMaxIdleConns(s.maxIdleConns)
		s.handle.SetConnMaxLifetime(s.connMaxLifetime)
	case "sqlite", "sqlite3":
		if strings.Contains(s.database, ":memory:") {
			s.handle.SetMaxIdleConns(1000)
			s.handle.SetConnMaxLifetime(0)
		}
	}

	return nil
}

// Open simply opens the database connection.
func (s *Store) Open() (bool, error) {
	err := s.open()

	if err != nil {
		return false, err
	}

	if err = s.Prepare(); err != nil {
		return false, err
	}

	return true, nil
}

// Close simply closes the database connection.
func (s *Store) Close() (bool, error) {
	if s.handle != nil {
		if err := s.handle.Close(); err != nil {
			return false, err
		}
	}

	return true, nil
}

// Ping just tests the database connection.
func (s *Store) Ping() (bool, error) {
	if s.handle != nil {
		if err := s.handle.Ping(); err != nil {
			return false, err
		}
	}

	return true, nil
}

// Migrator provides the migration client.
func (s *Store) Migrator(ctx context.Context) (*migrate.Migrator, error) {
	migrator := migrate.NewMigrator(
		s.handle,
		migrations.Migrations,
	)

	if err := migrator.Init(ctx); err != nil {
		return nil, err
	}

	return migrator, nil
}

// Pending counts the migrations that are not applied yet. It never writes: a
// database that was never migrated has no migration table and counts every
// migration as pending.
func (s *Store) Pending(ctx context.Context) (int, error) {
	if err := s.handle.PingContext(ctx); err != nil {
		return 0, err
	}

	total := len(migrations.Migrations.Sorted())

	applied, err := migrate.NewMigrator(
		s.handle,
		migrations.Migrations,
	).AppliedMigrations(ctx)

	if err != nil {
		// The table of the migrator does not exist before the first run.
		return total, nil
	}

	return max(total-len(applied), 0), nil
}

// Migrate handles a database migration.
func (s *Store) Migrate(ctx context.Context) (*migrate.MigrationGroup, error) {
	migrator, err := s.Migrator(ctx)

	if err != nil {
		return nil, err
	}

	if err := migrator.Lock(ctx); err != nil {
		return nil, err
	}

	defer func() {
		_ = migrator.Unlock(ctx)
	}()

	return migrator.Migrate(ctx)
}

// Rollback handles a database rollback.
func (s *Store) Rollback(ctx context.Context) (*migrate.MigrationGroup, error) {
	migrator, err := s.Migrator(ctx)

	if err != nil {
		return nil, err
	}

	if err := migrator.Lock(ctx); err != nil {
		return nil, err
	}

	defer func() {
		_ = migrator.Unlock(ctx)
	}()

	return migrator.Rollback(ctx)
}

func (s *Store) open() error {
	logging := bunslog.NewQueryHook(
		bunslog.WithQueryLogLevel(slog.LevelDebug),
		bunslog.WithSlowQueryLogLevel(slog.LevelWarn),
		bunslog.WithErrorQueryLogLevel(slog.LevelError),
		bunslog.WithSlowQueryThreshold(3*time.Second),
	)

	// Queries become spans of the trace they run in. The span carries the
	// query with its placeholders, never the values, which can be secrets.
	tracing := bunotel.NewQueryHook(
		bunotel.WithDBName(s.database),
	)

	switch s.driver {
	case "sqlite", "sqlite3":
		sqldb, err := sql.Open(
			sqliteshim.ShimName,
			fmt.Sprintf(
				"%s?%s",
				s.database,
				s.meta.Encode(),
			),
		)

		if err != nil {
			return err
		}

		s.handle = bun.NewDB(
			sqldb,
			sqlitedialect.New(),
		).WithQueryHook(
			logging,
		).WithQueryHook(
			tracing,
		)

		return nil
	case "mysql", "mariadb":
		var (
			sqldb *sql.DB
			err   error
		)

		if s.password != "" {
			sqldb, err = sql.Open(
				"mysql",
				fmt.Sprintf(
					"%s:%s@(%s:%s)/%s?%s",
					s.username,
					s.password,
					s.host,
					s.port,
					s.database,
					s.meta.Encode(),
				),
			)
		} else {
			sqldb, err = sql.Open(
				"mysql",
				fmt.Sprintf(
					"%s@(%s:%s)/%s?%s",
					s.username,
					s.host,
					s.port,
					s.database,
					s.meta.Encode(),
				),
			)
		}

		if err != nil {
			return err
		}

		s.handle = bun.NewDB(
			sqldb,
			mysqldialect.New(),
		).WithQueryHook(
			logging,
		).WithQueryHook(
			tracing,
		)

		return nil
	case "postgres", "postgresql":
		var (
			sqldb *sql.DB
		)

		sqldb = sql.OpenDB(
			pgdriver.NewConnector(
				pgdriver.WithDSN(
					postgresDSN(
						s.username,
						s.password,
						s.host,
						s.port,
						s.database,
						s.meta,
					),
				),
			),
		)

		s.handle = bun.NewDB(
			sqldb,
			pgdialect.New(),
		).WithQueryHook(
			logging,
		).WithQueryHook(
			tracing,
		)

		return nil
	}

	return ErrUnknownDriver
}

// postgresDSN builds the connection URL for the postgres driver, which
// takes nothing else than a URL.
func postgresDSN(username, password, host, port, database string, meta url.Values) string {
	dsn := &url.URL{
		Scheme:   "postgres",
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + database,
		RawQuery: meta.Encode(),
	}

	switch {
	case password != "":
		dsn.User = url.UserPassword(username, password)
	case username != "":
		dsn.User = url.User(username)
	}

	return dsn.String()
}

// NewStore initializes a new Bun
func NewStore(cfg config.Database, scim config.Scim, encrypt config.Encrypt, uploads upload.Upload, checker authz.Checker) (*Store, error) {
	client := &Store{
		scim:     scim,
		encrypt:  encrypt,
		upload:   uploads,
		authz:    checker,
		driver:   cfg.Driver,
		database: cfg.Name,
		username: cfg.Username,
		password: cfg.Password,
		meta:     url.Values{},
	}

	if val, ok := cfg.Options["maxOpenConns"]; ok {
		cur, err := strconv.Atoi(
			val,
		)

		if err != nil {
			return nil, fmt.Errorf("failed to parse maxOpenConns: %w", err)
		}

		client.maxOpenConns = cur
	} else {
		client.maxOpenConns = 25
	}

	if val, ok := cfg.Options["maxIdleConns"]; ok {
		cur, err := strconv.Atoi(
			val,
		)

		if err != nil {
			return nil, fmt.Errorf("failed to parse maxIdleConns: %w", err)
		}

		client.maxIdleConns = cur
	} else {
		client.maxIdleConns = 25
	}

	if val, ok := cfg.Options["connMaxLifetime"]; ok {
		cur, err := time.ParseDuration(
			val,
		)

		if err != nil {
			return nil, fmt.Errorf("failed to parse connMaxLifetime: %w", err)
		}

		client.connMaxLifetime = cur
	} else {
		client.connMaxLifetime = 5 * time.Minute
	}

	switch client.driver {
	case "sqlite", "sqlite3":
		client.driver = "sqlite3"

		client.meta.Add("_pragma", "journal_mode(WAL)")
		client.meta.Add("_pragma", "busy_timeout(5000)")
		client.meta.Add("_pragma", "foreign_keys(1)")
	case "mysql", "mariadb":
		client.driver = "mysql"

		client.host = cfg.Address
		client.port = "3306"

		if cfg.Port != "" {
			client.port = cfg.Port
		}

		if val, ok := cfg.Options["charset"]; ok {
			client.meta.Set("charset", val)
		} else {
			client.meta.Set("charset", "utf8")
		}

		if val, ok := cfg.Options["parseTime"]; ok {
			client.meta.Set("parseTime", val)
		} else {
			client.meta.Set("parseTime", "True")
		}

		if val, ok := cfg.Options["loc"]; ok {
			client.meta.Set("loc", val)
		} else {
			client.meta.Set("loc", "UTC")
		}

	case "postgres", "postgresql":
		client.driver = "postgres"

		client.host = cfg.Address
		client.port = "5432"

		if cfg.Port != "" {
			client.port = cfg.Port
		}

		if val, ok := cfg.Options["sslmode"]; ok {
			client.meta.Set("sslmode", val)
		} else {
			client.meta.Set("sslmode", "disable")
		}
	}

	client.bind()
	return client, nil
}

// MustStore simply calls NewStore and panics on an error.
func MustStore(cfg config.Database, scim config.Scim, encrypt config.Encrypt, uploads upload.Upload, checker authz.Checker) *Store {
	s, err := NewStore(cfg, scim, encrypt, uploads, checker)

	if err != nil {
		panic(err)
	}

	return s
}
