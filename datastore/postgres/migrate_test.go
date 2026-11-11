package postgres

import (
	"os"
	"sync"
	"testing"
)

// ownerStore connects as latchkey_owner to a database install.sql has set
// up, such as the one `just infra` starts. Tests skip without one.
func ownerStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("LATCHKEY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("LATCHKEY_TEST_POSTGRES_DSN not set")
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestMigrate(t *testing.T) {
	ctx := t.Context()
	s := ownerStore(t)

	// Two runners at once: the advisory lock serializes them and both succeed.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { errs[i] = s.Migrate(ctx) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}

	// This month's audit partition and the next two exist.
	var months int
	err := s.db.QueryRowContext(ctx, `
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
