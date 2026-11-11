package sqlite

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
)

func TestMigrate(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	// CheckSchema refuses a new file and never migrates it.
	for range 2 {
		if err := s.CheckSchema(ctx); !errors.Is(err, datastore.ErrSchemaBehind) {
			t.Fatalf("CheckSchema before migrating = %v, want ErrSchemaBehind", err)
		}
	}
	// Embedded products migrate at every start, so a second run is a no-op.
	for range 2 {
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}

	var foreignKeys, builtins int
	if err := s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Error("foreign keys are off; the schema relies on them")
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM roles WHERE builtin = 1").Scan(&builtins); err != nil {
		t.Fatal(err)
	}
	if builtins != 3 {
		t.Errorf("built-in roles = %d, want 3", builtins)
	}
}
