//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres"
)

// month is the first instant of the UTC month offset months from now.
func month(offset int) time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month()+time.Month(offset), 1, 0, 0, 0, 0, time.UTC)
}

// partition is the name of the audit partition of the month starting at m.
func partition(m time.Time) string { return "audit_log_" + m.Format("2006_01") }

// auditAt writes one audit entry at when, as the owner.
func auditAt(t *testing.T, owner *sql.DB, when time.Time) {
	t.Helper()
	_, err := owner.ExecContext(t.Context(),
		"INSERT INTO latchkey.audit_log (revision, actor, operation, created_at) VALUES (1, 'test', 'test.entry', $1)", when)
	if err != nil {
		t.Fatal(err)
	}
}

// count runs a query that returns one number.
func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The runtime role keeps the coming months' partitions in place, and gives
// any other month with entries in the default partition its own. Either
// way the entries move into their month, which stays append only.
func TestMaintainAudit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	app := open(t, appDSN(db))
	ownerDB, appDB := sqlDB(t, ownerDSN(db)), sqlDB(t, appDSN(db))

	// Next month's partition is missing, as after a long time without
	// upkeep, and a past month never had one, as for entries `latchkey
	// export` copies in. Both entries land in the default partition.
	next, past := month(1), month(-3)
	if _, err := ownerDB.ExecContext(ctx, "DROP TABLE latchkey."+partition(next)); err != nil {
		t.Fatal(err)
	}
	auditAt(t, ownerDB, next.Add(time.Hour))
	auditAt(t, ownerDB, past.Add(time.Hour))
	if n := count(t, ownerDB, "SELECT count(*) FROM latchkey.audit_log_default"); n != 2 {
		t.Fatalf("%d entries in the default partition, want 2", n)
	}
	for range 2 {
		if err := app.MaintainAudit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, ownerDB, "SELECT count(*) FROM latchkey.audit_log_default"); n != 0 {
		t.Fatalf("upkeep left %d entries in the default partition", n)
	}
	for _, m := range []time.Time{next, past} {
		if n := count(t, ownerDB, "SELECT count(*) FROM latchkey."+partition(m)); n != 1 {
			t.Fatalf("%d entries in %s, want 1", n, partition(m))
		}
		// The runtime role cannot rewrite a partition upkeep made.
		for _, rewrite := range []string{"DELETE FROM latchkey." + partition(m), "UPDATE latchkey." + partition(m) + " SET actor = 'other'"} {
			if _, err := appDB.ExecContext(ctx, rewrite); err == nil {
				t.Fatalf("latchkey_app can run %q", rewrite)
			}
		}
	}
}

// Pruning drops the months that ended before the cutoff's month, entries
// still in the default partition included. Only the owner can.
func TestPruneAudit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	ownerDB, appDB := sqlDB(t, ownerDSN(db)), sqlDB(t, appDSN(db))

	for _, offset := range []int{-5, -4, -3} {
		m := month(offset)
		_, err := ownerDB.ExecContext(ctx, "CREATE TABLE latchkey."+partition(m)+" PARTITION OF latchkey.audit_log FOR VALUES FROM ('"+
			m.Format(time.RFC3339)+"') TO ('"+m.AddDate(0, 1, 0).Format(time.RFC3339)+"')")
		if err != nil {
			t.Fatal(err)
		}
		auditAt(t, ownerDB, m.Add(time.Hour))
	}
	auditAt(t, ownerDB, month(-8).Add(time.Hour)) // no partition, so the default
	auditAt(t, ownerDB, month(-2).Add(time.Hour)) // no partition, so the default
	auditAt(t, ownerDB, time.Now())
	entries := func() int { return count(t, ownerDB, "SELECT count(*) FROM latchkey.audit_log") }

	// A cutoff that is not a past time is refused, by the store and by the
	// function itself, and none prunes anything.
	if _, err := postgres.PruneAudit(ctx, ownerDB, time.Now().Add(time.Hour)); !errors.Is(err, datastore.ErrInvalid) {
		t.Fatalf("a cutoff in the future: %v, want ErrInvalid", err)
	}
	for _, cutoff := range []string{"now() + interval '1 hour'", "'infinity'", "'-infinity'"} {
		if _, err := ownerDB.ExecContext(ctx, "SELECT latchkey.prune_audit_partitions("+cutoff+")"); err == nil {
			t.Fatalf("the function pruned to %s", cutoff)
		}
	}
	if n := count(t, ownerDB, "SELECT count(*) FROM latchkey.prune_audit_partitions(NULL)"); n != 0 {
		t.Fatalf("a NULL cutoff dropped %d months", n)
	}
	// Nor can the runtime role prune.
	cutoff := month(-3).AddDate(0, 0, 10)
	if _, err := postgres.PruneAudit(ctx, appDB, cutoff); err == nil {
		t.Fatal("latchkey_app can prune the audit log")
	}
	if n := entries(); n != 6 {
		t.Fatalf("refused prunes left %d entries, want 6", n)
	}

	// Months are UTC whatever the session's zone. An hour before the month
	// four back began is still five back, which has not ended before
	// itself, though far enough east that instant is already four back.
	east, err := ownerDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = east.Close() }()
	if _, err := east.ExecContext(ctx, "SET TimeZone = 'Pacific/Kiritimati'"); err != nil {
		t.Fatal(err)
	}
	var dropped int
	if err := east.QueryRowContext(ctx, "SELECT count(*) FROM latchkey.prune_audit_partitions($1)", month(-4).Add(-time.Hour)).Scan(&dropped); err != nil || dropped != 1 {
		t.Fatalf("pruning to an hour before a month began dropped %d months, %v, want only the one eight back", dropped, err)
	}
	if n := entries(); n != 5 {
		t.Fatalf("%d entries left, want 5", n)
	}

	// While anything reads the log, a prune gives up rather than hold audit
	// writes behind its drop.
	reader, err := ownerDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ExecContext(ctx, "LOCK TABLE latchkey.audit_log IN ACCESS SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	_, err = postgres.PruneAudit(waitCtx, ownerDB, cutoff)
	cancel()
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a prune behind a reader: %v, want it to give up on its own", err)
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}

	// The cutoff is inside the month three back, which has not ended.
	months, err := postgres.PruneAudit(ctx, ownerDB, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{month(-5).Format("2006-01"), month(-4).Format("2006-01")}; !slices.Equal(months, want) {
		t.Fatalf("pruned months %v, want %v", months, want)
	}
	// Left are the months three and two back, each with its entry, and today's.
	if n := entries(); n != 3 {
		t.Fatalf("%d entries after pruning, want 3", n)
	}
	for _, offset := range []int{-3, -2} {
		if n := count(t, ownerDB, "SELECT count(*) FROM latchkey."+partition(month(offset))); n != 1 {
			t.Fatalf("the month %d back kept %d entries, want 1", -offset, n)
		}
	}
	// Nothing more ended before the cutoff, and the log still takes writes.
	if months, err := postgres.PruneAudit(ctx, ownerDB, cutoff); err != nil || len(months) != 0 {
		t.Fatalf("a second prune = %v, %v, want nothing", months, err)
	}
	auditAt(t, ownerDB, time.Now())
}
