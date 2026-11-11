package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/galaxy-io/latchkey/datastore/postgres"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
)

// MigrateFromEnv applies the selected datastore's migrations. On Postgres it
// first waits for the database, so a migrate job rides out Postgres still
// starting on a fresh install.
func MigrateFromEnv(ctx context.Context) error {
	return withDB(func(db *sql.DB, backend string) error {
		if backend == "sqlite" {
			return sqlite.Migrate(ctx, db)
		}
		if err := waitForDB(ctx, db); err != nil {
			return err
		}
		return postgres.Migrate(ctx, db)
	})
}

// CheckFromEnv runs the startup schema check. Postgres refuses to start on a
// schema behind this build. SQLite has one owner, so it migrates instead.
func CheckFromEnv(ctx context.Context) error {
	return withDB(func(db *sql.DB, backend string) error {
		if backend == "sqlite" {
			return sqlite.Migrate(ctx, db)
		}
		return postgres.CheckSchema(ctx, db)
	})
}

func withDB(fn func(db *sql.DB, backend string) error) error {
	switch backend := os.Getenv("LATCHKEY_DATASTORE"); backend {
	case "", "postgres":
		dsn := os.Getenv("LATCHKEY_POSTGRES_DSN")
		if dsn == "" {
			return errors.New("LATCHKEY_POSTGRES_DSN is required")
		}
		db, err := postgres.OpenDB(dsn)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		return fn(db, "postgres")
	case "sqlite":
		path := os.Getenv("LATCHKEY_SQLITE_PATH")
		if path == "" {
			return errors.New("LATCHKEY_SQLITE_PATH is required")
		}
		db, err := sqlite.OpenDB(path)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		return fn(db, "sqlite")
	default:
		return fmt.Errorf("unknown LATCHKEY_DATASTORE %q (postgres, sqlite)", backend)
	}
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
			return fmt.Errorf("database not reachable: %w", err)
		}
		slog.InfoContext(ctx, "waiting for database", "error", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
