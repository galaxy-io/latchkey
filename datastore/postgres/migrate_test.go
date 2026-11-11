//go:build integration

package postgres

import (
	"errors"
	"sync"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
)

func TestMigrate(t *testing.T) {
	ctx := t.Context()
	owner := open(t, ownerDSN)

	// Before migrating, the runtime refuses to start.
	if err := open(t, appDSN).CheckSchema(ctx); !errors.Is(err, datastore.ErrSchemaBehind) {
		t.Fatalf("CheckSchema before migrating = %v, want ErrSchemaBehind", err)
	}

	// Two runners at once: the advisory lock serializes them and both succeed.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { errs[i] = owner.Migrate(ctx) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	// The runtime role can read the schema version but not change it.
	app := open(t, appDSN)
	if err := app.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := app.db.ExecContext(ctx, "DELETE FROM goose_db_version"); err == nil {
		t.Error("latchkey_app can write goose_db_version")
	}

	// This month's audit partition and the next two exist.
	var months int
	err := owner.db.QueryRowContext(ctx, `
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
