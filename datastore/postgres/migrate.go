package postgres

import (
	"context"
	"database/sql"
	"embed"
	"errors"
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

// Migrate grants latchkey_app and latchkey_purger their access, applies
// pending migrations to ownerDB, then makes sure the audit log has its
// partitions ahead. ownerDB must connect as latchkey_owner, and install.sql's
// roles and schema must exist, or it returns ErrBoundary. An advisory lock
// serializes concurrent runners. Embedded products with their own *sql.DB
// call it from their migration step, never at boot.
func Migrate(ctx context.Context, ownerDB *sql.DB) error {
	if err := prepare(ctx, ownerDB); err != nil {
		return fmt.Errorf("datastore/postgres: prepare schema: %w", err)
	}
	// A locker of its own: a locker's retry budget is spent, never reset.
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

// grants are what latchkey_owner sets up for itself before the migrations,
// so latchkey_app can use every table they create and only the roles named
// in a migration can run its functions. Each statement is idempotent.
var grants = []string{
	"REVOKE ALL ON SCHEMA latchkey FROM PUBLIC",
	"GRANT USAGE ON SCHEMA latchkey TO latchkey_app, latchkey_purger",
	"ALTER DEFAULT PRIVILEGES IN SCHEMA latchkey GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO latchkey_app",
	"ALTER DEFAULT PRIVILEGES IN SCHEMA latchkey GRANT USAGE, SELECT ON SEQUENCES TO latchkey_app",
	// Not IN SCHEMA: a per-schema default can only add to the global
	// defaults, so it cannot take away PUBLIC's EXECUTE.
	"ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC",
}

// ErrBoundary is returned by Migrate when it does not connect as
// latchkey_owner, or schema latchkey is missing or owned by another role.
// Granting from either would hand another role the boundary.
var ErrBoundary = errors.New("datastore/postgres: migrate needs latchkey_owner and schema latchkey owned by it (install.sql)")

// prepare applies grants on one connection under the migration lock, after
// checking the caller and the schema's owner. It runs on every Migrate, so
// a database installed by an older install.sql that did this itself is
// unchanged.
func prepare(ctx context.Context, ownerDB *sql.DB) (err error) {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	conn, err := ownerDB.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	// The locker retries a non-blocking lock, so a waiting runner never
	// holds a snapshot that a CREATE INDEX CONCURRENTLY would wait on.
	if err := locker.SessionLock(ctx, conn); err != nil {
		return err
	}
	defer func() {
		if uerr := locker.SessionUnlock(context.WithoutCancel(ctx), conn); err == nil {
			err = uerr
		}
	}()
	var user string
	var owner sql.NullString
	if err := conn.QueryRowContext(ctx, `
		SELECT current_user, (SELECT nspowner::regrole::text FROM pg_namespace WHERE nspname = 'latchkey')`).Scan(&user, &owner); err != nil {
		return err
	}
	if user != "latchkey_owner" || owner.String != "latchkey_owner" {
		return fmt.Errorf("%w: connected as %s, schema latchkey owned by %q", ErrBoundary, user, owner.String)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range grants {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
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
