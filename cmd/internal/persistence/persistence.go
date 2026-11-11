// Package persistence opens the datastore the environment selects.
// LATCHKEY_DATASTORE picks postgres (the default) or sqlite. Postgres
// connects with LATCHKEY_POSTGRES_DSN, as latchkey_owner to migrate and as
// latchkey_app at runtime. SQLite opens the file at LATCHKEY_SQLITE_PATH.
package persistence

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
)

// FromEnv opens the selected datastore.
func FromEnv(ctx context.Context) (datastore.Store, error) {
	switch backend := os.Getenv("LATCHKEY_DATASTORE"); backend {
	case "", "postgres":
		dsn := os.Getenv("LATCHKEY_POSTGRES_DSN")
		if dsn == "" {
			return nil, errors.New("LATCHKEY_POSTGRES_DSN is required")
		}
		return postgres.Open(ctx, dsn)
	case "sqlite":
		path := os.Getenv("LATCHKEY_SQLITE_PATH")
		if path == "" {
			return nil, errors.New("LATCHKEY_SQLITE_PATH is required")
		}
		return sqlite.Open(path)
	default:
		return nil, fmt.Errorf("unknown LATCHKEY_DATASTORE %q (postgres, sqlite)", backend)
	}
}
