package postgres

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/galaxy-io/latchkey/datastore"
)

//go:embed migrations/*.sql
var migrations embed.FS

// auditMonthsAhead is how many months of audit partitions exist beyond the
// current one.
const auditMonthsAhead = 2

// Migrate applies pending migrations to ownerDB, then makes sure the audit
// log has its partitions ahead. ownerDB must connect as latchkey_owner. A
// session advisory lock serializes concurrent runners, and a database that
// is already current takes no lock. Embedded products with their own
// *sql.DB call it from their migration step, never at boot.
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

// CheckSchema returns datastore.ErrSchemaBehind unless the database has
// every migration this build ships. The runtime calls it at startup as
// latchkey_app. A newer schema is fine, because every migration stays
// compatible with the previous release.
func CheckSchema(ctx context.Context, db *sql.DB) error {
	p, err := provider(db)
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

// SchemaVersions reports the migration db is at and the newest one this
// build ships.
func SchemaVersions(ctx context.Context, db *sql.DB) (current, built int64, err error) {
	p, err := provider(db)
	if err != nil {
		return 0, 0, err
	}
	return p.GetVersions(ctx)
}
