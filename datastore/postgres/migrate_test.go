package postgres_test

import (
	"database/sql"
	"os"
	"sync"
	"testing"

	"github.com/galaxy-io/latchkey/datastore/postgres"
)

// ownerDB connects as latchkey_owner to a database install.sql has set up,
// such as the one `just infra` starts. Tests skip without one.
func ownerDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("LATCHKEY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("LATCHKEY_TEST_POSTGRES_DSN not set")
	}
	db, err := postgres.OpenDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMigrate(t *testing.T) {
	ctx := t.Context()
	db := ownerDB(t)

	// Two runners at once: the advisory lock serializes them and both succeed.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { errs[i] = postgres.Migrate(ctx, db) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := postgres.CheckSchema(ctx, db); err != nil {
		t.Fatal(err)
	}

	// This month's audit partition and the next two exist.
	var months int
	err := db.QueryRowContext(ctx, `
		SELECT count(*) FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
		 WHERE i.inhparent = 'latchkey.audit_log'::regclass
		   AND c.relname <> 'audit_log_default'
		   AND c.relname >= 'audit_log_' || to_char(now() AT TIME ZONE 'UTC', 'YYYY_MM')`).Scan(&months)
	if err != nil {
		t.Fatal(err)
	}
	if months < 3 {
		t.Errorf("audit partitions from this month on = %d, want at least 3", months)
	}
}
