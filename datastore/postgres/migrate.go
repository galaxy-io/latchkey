package postgres

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/galaxy-io/latchkey/datastore"
)

//go:embed migrations/*.sql
var migrations embed.FS

// auditMonthsAhead is how many months of audit partitions exist beyond the
// current one.
const auditMonthsAhead = 2

// ErrSchemaBehind means the database is missing migrations this build needs.
// Run `server -migrate` with owner credentials first.
var ErrSchemaBehind = errors.New("datastore/postgres: schema is behind this build; run server -migrate")

// Store is the Postgres datastore.
type Store struct {
	db *sql.DB
}

var _ datastore.Store = (*Store)(nil)

// Open connects with dsn: latchkey_owner credentials to migrate,
// latchkey_app credentials at runtime.
func Open(dsn string) (*Store, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("datastore/postgres: open: %w", err)
	}
	return &Store{db: db}, nil
}

// Migrate waits for the database, so a migrate job rides out Postgres still
// starting on a fresh install, then applies pending migrations.
func (s *Store) Migrate(ctx context.Context) error {
	if err := waitForDB(ctx, s.db); err != nil {
		return err
	}
	return Migrate(ctx, s.db)
}

// CheckSchema returns ErrSchemaBehind unless the database has every
// migration this build ships.
func (s *Store) CheckSchema(ctx context.Context) error { return CheckSchema(ctx, s.db) }

// Close closes the connection pool.
func (s *Store) Close() error { return s.db.Close() }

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

// waitForDB pings until the database accepts connections, for up to five
// minutes.
func waitForDB(ctx context.Context, db *sql.DB) error {
	deadline := time.Now().Add(5 * time.Minute)
	for {
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := db.PingContext(pingCtx)
		cancel()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("datastore/postgres: database not reachable: %w", err)
		}
		slog.InfoContext(ctx, "waiting for database", "error", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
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
