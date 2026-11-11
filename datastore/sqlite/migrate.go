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

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver
)

//go:embed migrations/*.sql
var migrations embed.FS

// OpenDB opens (creating if needed) the database at path with the pragmas the
// schema relies on, foreign keys above all. ":memory:" opens a private
// in-memory database.
func OpenDB(path string) (*sql.DB, error) {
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
	return db, nil
}

// Migrate applies pending migrations. Embedded mode runs it at every start,
// since one process owns the file.
func Migrate(ctx context.Context, db *sql.DB) error {
	dir, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("datastore/sqlite: migrations: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, dir)
	if err != nil {
		return fmt.Errorf("datastore/sqlite: goose: %w", err)
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("datastore/sqlite: migrate: %w", err)
	}
	return nil
}
