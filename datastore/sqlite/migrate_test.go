package sqlite_test

import (
	"path/filepath"
	"testing"

	"github.com/galaxy-io/latchkey/datastore/sqlite"
)

func TestMigrate(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.OpenDB(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// Embedded mode migrates at every start, so a second run is a no-op.
	for range 2 {
		if err := sqlite.Migrate(ctx, db); err != nil {
			t.Fatal(err)
		}
	}

	var foreignKeys, builtins int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Error("foreign keys are off; the schema relies on them")
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM roles WHERE builtin = 1").Scan(&builtins); err != nil {
		t.Fatal(err)
	}
	if builtins != 3 {
		t.Errorf("built-in roles = %d, want 3", builtins)
	}
}
