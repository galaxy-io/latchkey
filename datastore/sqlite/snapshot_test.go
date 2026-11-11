package sqlite

import (
	_ "embed"
	"path/filepath"
	"testing"

	"github.com/galaxy-io/latchkey/datastore/storetest"
)

//go:embed testdata/worked_example.sql
var workedExample string

func TestWorkedExample(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(t.Context(), workedExample); err != nil {
		t.Fatal(err)
	}
	storetest.WorkedExample(t, s)
}
