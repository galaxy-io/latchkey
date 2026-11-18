// Package postgres is Latchkey's Postgres datastore. Migrations run as
// latchkey_owner, the runtime connects as latchkey_app, and both live in
// schema latchkey (datastore/postgres/install.sql).
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/write"
)

// Store is the Postgres datastore. Runtime queries use the pgx pool; goose
// needs database/sql, so migrations use a handle over the same pool. The
// embedded Writer runs the shared write rules over s.write, and the embedded
// Reader the management reads over s.readTenant.
type Store struct {
	write.Writer
	write.Reader
	pool *pgxpool.Pool
	db   *sql.DB
}

var _ datastore.Store = (*Store)(nil)

// Open connects with dsn: latchkey_owner credentials to migrate,
// latchkey_app credentials at runtime. Creating a pool does not connect, so
// Open waits until Postgres accepts connections. A migrate job or a server
// started alongside a fresh Postgres rides out its startup.
func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("datastore/postgres: open: %w", err)
	}
	if err := waitForDB(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	s := &Store{pool: pool, db: stdlib.OpenDBFromPool(pool)}
	s.Writer = write.NewWriter(s.write)
	s.Reader = write.NewReader(s.readTenant)
	return s, nil
}

// Migrate applies pending migrations.
func (s *Store) Migrate(ctx context.Context) error { return Migrate(ctx, s.db) }

// CheckSchema returns datastore.ErrSchemaBehind unless the database has
// every migration this build ships.
func (s *Store) CheckSchema(ctx context.Context) error { return CheckSchema(ctx, s.db) }

// Close closes the connection pool.
func (s *Store) Close() error {
	err := s.db.Close()
	s.pool.Close()
	return err
}

// waitForDB pings until the database accepts connections, for up to five
// minutes.
func waitForDB(ctx context.Context, pool *pgxpool.Pool) error {
	deadline := time.Now().Add(5 * time.Minute)
	for {
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := pool.Ping(pingCtx)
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
