//go:build integration

package postgres_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres"
)

func TestMigrate(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, installedTemplate)

	// Before migrating, the runtime refuses to start.
	if err := open(t, appDSN(db)).CheckSchema(ctx); !errors.Is(err, datastore.ErrSchemaBehind) {
		t.Fatalf("CheckSchema before migrating = %v, want ErrSchemaBehind", err)
	}

	// Two runners on a fresh database at once: the advisory lock serializes
	// them and both succeed.
	runners := []*postgres.Store{open(t, ownerDSN(db)), open(t, ownerDSN(db))}
	var wg sync.WaitGroup
	errs := make([]error, len(runners))
	for i, s := range runners {
		wg.Go(func() { errs[i] = s.Migrate(ctx) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	// The runtime role can read the schema version but not change it.
	app := open(t, appDSN(db))
	if err := app.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB(t, appDSN(db)).ExecContext(ctx, "DELETE FROM goose_db_version"); err == nil {
		t.Error("latchkey_app can write goose_db_version")
	}

	// This month's audit partition and the next two exist.
	var months int
	err := sqlDB(t, ownerDSN(db)).QueryRowContext(ctx, `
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

// A schema one migration behind the build makes the runtime refuse to start.
func TestCheckSchemaBehindByOne(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	// Forget the newest migration, as if this build shipped one more.
	if err := exec(ctx, connString(db, "postgres", "postgres"),
		"DELETE FROM latchkey.goose_db_version WHERE version_id = (SELECT max(version_id) FROM latchkey.goose_db_version)"); err != nil {
		t.Fatal(err)
	}
	if err := open(t, appDSN(db)).CheckSchema(ctx); !errors.Is(err, datastore.ErrSchemaBehind) {
		t.Fatalf("CheckSchema one migration behind = %v, want ErrSchemaBehind", err)
	}
}
