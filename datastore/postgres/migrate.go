package postgres

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var migrations embed.FS

// auditMonthsAhead is how many months of audit partitions exist beyond the
// current one.
const auditMonthsAhead = 2

// ErrSchemaBehind means the database is missing migrations this build needs.
// Run `server -migrate` with owner credentials first.
var ErrSchemaBehind = errors.New("datastore/postgres: schema is behind this build; run server -migrate")

// OpenDB opens a database/sql handle over pgx, which goose needs.
func OpenDB(dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("datastore/postgres: open: %w", err)
	}
	return db, nil
}

// Migrate applies pending migrations, then makes sure the audit log has its
// partitions ahead. ownerDB must connect as latchkey_owner. A session
// advisory lock serializes concurrent runners, and a database that is
// already current takes no lock. Embedded products call it from their own
// migration step, never at boot.
func Migrate(ctx context.Context, ownerDB *sql.DB) error {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("datastore/postgres: migration lock: %w", err)
	}
	p, err := provider(ownerDB, goose.WithSessionLocker(locker))
	if err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("datastore/postgres: migrate: %w", err)
	}
	if _, err := ownerDB.ExecContext(ctx, "SELECT latchkey.ensure_audit_partitions($1)", auditMonthsAhead); err != nil {
		return fmt.Errorf("datastore/postgres: audit partitions: %w", err)
	}
	return nil
}

// CheckSchema returns ErrSchemaBehind unless the database has every
// migration this build ships. The runtime calls it at startup as
// latchkey_app. A newer schema is fine, because every migration stays
// compatible with the previous release.
func CheckSchema(ctx context.Context, db *sql.DB) error {
	p, err := provider(db)
	if err != nil {
		return err
	}
	current, target, err := p.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("%w (reading the schema version: %w)", ErrSchemaBehind, err)
	}
	if current < target {
		return fmt.Errorf("%w (database at %d, build needs %d)", ErrSchemaBehind, current, target)
	}
	return nil
}

func provider(db *sql.DB, opts ...goose.ProviderOption) (*goose.Provider, error) {
	dir, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, fmt.Errorf("datastore/postgres: migrations: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, dir, opts...)
	if err != nil {
		return nil, fmt.Errorf("datastore/postgres: goose: %w", err)
	}
	return p, nil
}
