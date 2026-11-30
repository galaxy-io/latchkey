package sqlite

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
)

// Pruning deletes the entries created before the cutoff and no others.
func TestPruneAudit(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	for _, when := range []time.Time{cutoff.AddDate(-1, 0, 0), cutoff.Add(-time.Millisecond), cutoff, cutoff.Add(time.Hour)} {
		_, err := s.db.ExecContext(ctx, "INSERT INTO audit_log (revision, actor, operation, created_at) VALUES (1, 'test', 'test.entry', ?)", when.Format(auditTime))
		if err != nil {
			t.Fatal(err)
		}
	}
	// A cutoff in another zone is the same instant.
	deleted, err := s.PruneAudit(ctx, cutoff.In(time.FixedZone("east", 5*60*60)))
	if err != nil || deleted != 2 {
		t.Fatalf("PruneAudit = %d, %v, want the 2 older entries deleted", deleted, err)
	}
	var oldest string
	if err := s.db.QueryRowContext(ctx, "SELECT min(created_at) FROM audit_log").Scan(&oldest); err != nil || oldest != cutoff.Format(auditTime) {
		t.Fatalf("the oldest entry left is %q, %v, want the one at the cutoff", oldest, err)
	}
	if deleted, err := s.PruneAudit(ctx, cutoff); err != nil || deleted != 0 {
		t.Fatalf("a second prune = %d, %v, want 0", deleted, err)
	}
	// A cutoff in the future would delete what is still being written.
	if _, err := s.PruneAudit(ctx, time.Now().Add(time.Hour)); !errors.Is(err, datastore.ErrInvalid) {
		t.Fatalf("a cutoff in the future: %v, want ErrInvalid", err)
	}
	var left int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM audit_log").Scan(&left); err != nil || left != 2 {
		t.Fatalf("%d entries left, %v, want 2", left, err)
	}
}
