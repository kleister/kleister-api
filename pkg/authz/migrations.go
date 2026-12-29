package authz

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"time"

	"github.com/openfga/openfga/assets"
	"github.com/openfga/openfga/pkg/storage/migrate"
	"github.com/pressly/goose/v3"
)

const (
	migrationTimeout     = 30 * time.Second
	migrationPingTimeout = 5 * time.Second
)

// mysqlPatch replaces a statement of one of OpenFGA's migrations for MySQL.
type mysqlPatch struct {
	file string
	old  string
	new  string
}

// mysqlPatches make OpenFGA's migrations for MySQL run on MariaDB as well.
// Each statement must be found exactly once, so an update of OpenFGA that
// changes one of them fails the start and the tests instead of passing
// silently. Drop an entry when a release of OpenFGA no longer needs it; none
// of them is sent upstream yet.
var mysqlPatches = []mysqlPatch{
	// MariaDB has no LOCK clause on DROP INDEX and answers with a syntax
	// error. ALTER TABLE … DROP INDEX is the same operation with the same
	// lock, and MySQL takes it too.
	{
		file: "007_collate_object_id.sql",
		old:  "DROP INDEX idx_reverse_lookup_user ON tuple LOCK = NONE;",
		new:  "ALTER TABLE tuple DROP INDEX idx_reverse_lookup_user, LOCK = NONE;",
	},
	{
		file: "007_collate_object_id.sql",
		old:  "DROP INDEX idx_user_lookup on tuple LOCK = NONE;",
		new:  "ALTER TABLE tuple DROP INDEX idx_user_lookup, LOCK = NONE;",
	},
}

// mysqlMigrations answers the migrations that OpenFGA embeds for MySQL with
// mysqlPatches applied in memory.
func mysqlMigrations() (fs.FS, error) {
	base, err := fs.Sub(assets.EmbedMigrations, assets.MySQLMigrationDir)

	if err != nil {
		return nil, err
	}

	patched := make(map[string][]byte)

	for _, patch := range mysqlPatches {
		content, ok := patched[patch.file]

		if !ok {
			content, err = fs.ReadFile(base, patch.file)

			if err != nil {
				return nil, fmt.Errorf("failed to patch authz migration: %w", err)
			}
		}

		if found := bytes.Count(content, []byte(patch.old)); found != 1 {
			return nil, fmt.Errorf(
				"failed to patch authz migration %s: statement %q found %d times",
				patch.file,
				patch.old,
				found,
			)
		}

		patched[patch.file] = bytes.Replace(content, []byte(patch.old), []byte(patch.new), 1)
	}

	return patchedFS{
		FS:      base,
		patched: patched,
	}, nil
}

// patchedFS is a file system in which some files have another content.
type patchedFS struct {
	fs.FS
	patched map[string][]byte
}

func (p patchedFS) Open(name string) (fs.File, error) {
	file, err := p.FS.Open(name)

	if err != nil {
		return nil, err
	}

	content, ok := p.patched[name]

	if !ok {
		return file, nil
	}

	return &patchedFile{
		File:   file,
		reader: bytes.NewReader(content),
	}, nil
}

type patchedFile struct {
	fs.File
	reader *bytes.Reader
}

func (p *patchedFile) Read(b []byte) (int, error) {
	return p.reader.Read(b)
}

func (p *patchedFile) Stat() (fs.FileInfo, error) {
	info, err := p.File.Stat()

	if err != nil {
		return nil, err
	}

	return patchedInfo{
		FileInfo: info,
		size:     p.reader.Size(),
	}, nil
}

type patchedInfo struct {
	fs.FileInfo
	size int64
}

func (p patchedInfo) Size() int64 {
	return p.size
}

// runMigrations brings the schema of the embedded datastore up to date.
// OpenFGA's own runner takes no other files than the embedded ones, so MySQL
// and MariaDB are migrated here, with the same tool and the same version
// table that OpenFGA reads afterwards.
func runMigrations(engine, uri string) error {
	if engine != "mysql" {
		return migrate.RunMigrations(migrate.MigrationConfig{
			Engine:      engine,
			URI:         uri,
			Timeout:     migrationTimeout,
			PingTimeout: migrationPingTimeout,
		})
	}

	files, err := mysqlMigrations()

	if err != nil {
		return err
	}

	db, err := sql.Open("mysql", uri)

	if err != nil {
		return fmt.Errorf("failed to open a connection to the datastore: %w", err)
	}

	defer func() { _ = db.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), migrationPingTimeout)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("failed to initialize database connection: %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectMySQL, db, files)

	if err != nil {
		return fmt.Errorf("failed to read migrations: %w", err)
	}

	if _, err := provider.Up(context.Background()); err != nil {
		return fmt.Errorf("failed to run migrations: %w", err)
	}

	return nil
}
