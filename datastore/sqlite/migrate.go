// Package sqlite is Latchkey's SQLite datastore for embedded mode. The data
// lives in its own file, latchkey.db, next to the product's.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/write"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store is the SQLite datastore. The embedded Writer runs the shared write
// rules over s.write, and the embedded Reader the management reads over
// s.readTenant.
type Store struct {
	write.Writer
	write.Reader
	db *sql.DB
}

var _ datastore.Store = (*Store)(nil)

// Open opens (creating if needed) the database at path with the pragmas the
// schema relies on, foreign keys above all. ":memory:" opens a private
// in-memory database.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, fmt.Errorf("datastore/sqlite: create directory: %w", err)
		}
	}
	pragmas := []string{"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(1)"}
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: url.Values{"_pragma": pragmas}.Encode()}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("datastore/sqlite: open: %w", err)
	}
	// One connection serializes every transaction and keeps an in-memory
	// database from splitting across pool connections.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	s.Writer = write.NewWriter(s.write)
	s.Reader = write.NewReader(s.readTenant)
	return s, nil
}

// Migrate applies pending migrations.
func (s *Store) Migrate(ctx context.Context) error { return Migrate(ctx, s.db) }

// CheckSchema returns datastore.ErrSchemaBehind unless the database has
// every migration this build ships. Embedded products call Migrate at
// startup themselves, since one process owns the file.
func (s *Store) CheckSchema(ctx context.Context) error {
	p, err := provider(s.db)
	if err != nil {
		return err
	}
	current, target, err := p.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("%w (reading the schema version: %w)", datastore.ErrSchemaBehind, err)
	}
	if current < target {
		return fmt.Errorf("%w (database at %d, build needs %d)", datastore.ErrSchemaBehind, current, target)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// migrating runs one Migrate at a time in this process. SQLite has no
// migration lock like Postgres's advisory lock, and one process owns the
// file, so a process-wide lock is enough.
var migrating sync.Mutex

// Migrate applies pending migrations to db. Calls from one process run one
// at a time; another process must not migrate the same file at once.
func Migrate(ctx context.Context, db *sql.DB) error {
	migrating.Lock()
	defer migrating.Unlock()
	p, err := provider(db)
	if err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("datastore/sqlite: migrate: %w", err)
	}
	return nil
}

func provider(db *sql.DB) (*goose.Provider, error) {
	dir, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, fmt.Errorf("datastore/sqlite: migrations: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, dir)
	if err != nil {
		return nil, fmt.Errorf("datastore/sqlite: goose: %w", err)
	}
	return p, nil
}

// SchemaVersions reports the migration db is at and the newest one this
// build ships.
func SchemaVersions(ctx context.Context, db *sql.DB) (current, built int64, err error) {
	p, err := provider(db)
	if err != nil {
		return 0, 0, err
	}
	return p.GetVersions(ctx)
}
