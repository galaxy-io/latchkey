package sqlite

import (
	"path/filepath"
	"testing"

	"github.com/galaxy-io/latchkey/datastore/storetest"
)

func TestWrites(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	storetest.Writes(t, s, audits(s))
}

func TestDirectory(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	storetest.Directory(t, s, audits(s))
}

func audits(s *Store) storetest.AuditFunc {
	return func(t *testing.T, tenant string) []storetest.Audit {
		t.Helper()
		var id any // NULL for the instance
		if tenant != "" {
			id = tenant
		}
		rows, err := s.db.QueryContext(t.Context(), `
			SELECT operation, revision, actor, coalesce(impersonator, '') FROM audit_log
			 WHERE tenant_id IS ? ORDER BY id`, id)
		if err != nil {
			t.Fatal(err)
		}
		// One connection: close the rows before the next write needs it.
		defer rows.Close()
		var entries []storetest.Audit
		for rows.Next() {
			var a storetest.Audit
			if err := rows.Scan(&a.Operation, &a.Revision, &a.Actor, &a.Impersonator); err != nil {
				t.Fatal(err)
			}
			entries = append(entries, a)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return entries
	}
}
