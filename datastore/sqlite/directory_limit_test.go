package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/write"
	"github.com/galaxy-io/latchkey/engine"
)

// countingQueries counts the calls a directory write makes. Its embedded
// Queries is left nil, so a call to a method it does not count panics, and
// fail names a method that returns an error instead.
type countingQueries struct {
	write.Queries
	real  write.Queries
	calls map[string]int
	fail  string
}

var errInjected = errors.New("injected failure")

func (c *countingQueries) LockTenant(ctx context.Context, tenant string) (int64, bool, error) {
	c.calls["LockTenant"]++
	return c.real.LockTenant(ctx, tenant)
}

func (c *countingQueries) BumpTenant(ctx context.Context, tenant string) (int64, error) {
	c.calls["BumpTenant"]++
	return c.real.BumpTenant(ctx, tenant)
}

func (c *countingQueries) InsertAudits(ctx context.Context, entries []write.Audit) error {
	c.calls["InsertAudits"]++
	return c.real.InsertAudits(ctx, entries)
}

func (c *countingQueries) Notify(ctx context.Context, payload string) error {
	c.calls["Notify"]++
	return c.real.Notify(ctx, payload)
}

func (c *countingQueries) DirectorySubjects(ctx context.Context, tenant string, subjects []engine.Subject) ([]write.DirectorySubject, error) {
	c.calls["DirectorySubjects"]++
	return c.real.DirectorySubjects(ctx, tenant, subjects)
}

func (c *countingQueries) DirectoryGroups(ctx context.Context, tenant string, externalIDs []string) ([]write.DirectoryGroup, error) {
	c.calls["DirectoryGroups"]++
	return c.real.DirectoryGroups(ctx, tenant, externalIDs)
}

func (c *countingQueries) Memberships(ctx context.Context, tenant string, members []write.Membership) ([]write.Membership, error) {
	c.calls["Memberships"]++
	return c.real.Memberships(ctx, tenant, members)
}

func (c *countingQueries) PutDirectorySubjects(ctx context.Context, tenant string, subjects []write.DirectorySubject) error {
	c.calls["PutDirectorySubjects"]++
	return c.real.PutDirectorySubjects(ctx, tenant, subjects)
}

func (c *countingQueries) PutDirectoryGroups(ctx context.Context, tenant string, groups []write.DirectoryGroup) error {
	c.calls["PutDirectoryGroups"]++
	if c.fail == "PutDirectoryGroups" {
		return errInjected
	}
	return c.real.PutDirectoryGroups(ctx, tenant, groups)
}

func (c *countingQueries) ClearGroupMembers(ctx context.Context, tenant string, groupIDs []string) error {
	c.calls["ClearGroupMembers"]++
	return c.real.ClearGroupMembers(ctx, tenant, groupIDs)
}

func (c *countingQueries) AddMembers(ctx context.Context, tenant string, members []write.Membership) error {
	c.calls["AddMembers"]++
	return c.real.AddMembers(ctx, tenant, members)
}

func (c *countingQueries) RemoveMembers(ctx context.Context, tenant string, members []write.Membership) error {
	c.calls["RemoveMembers"]++
	return c.real.RemoveMembers(ctx, tenant, members)
}

func (c *countingQueries) GroupMembers(ctx context.Context, tenant, groupID string) ([]engine.Subject, error) {
	c.calls["GroupMembers"]++
	return c.real.GroupMembers(ctx, tenant, groupID)
}

// dirOp is one directory change, as data, so a test can both apply it and
// name what it touches.
type dirOp struct {
	kind    string // upsert, deactivate, group, delete, add, remove
	group   string
	subject engine.Subject
	name    string
	version int64
}

func (o dirOp) apply(ctx context.Context, tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
	switch o.kind {
	case "upsert":
		return tx.UpsertSubject(ctx, datastore.SubjectSpec{Subject: o.subject, DisplayName: o.name}, true, o.version)
	case "deactivate":
		return tx.DeactivateSubject(ctx, o.subject, o.version)
	case "group":
		return tx.UpsertGroup(ctx, o.group, o.name, o.version)
	case "delete":
		return tx.DeleteGroup(ctx, o.group, o.version)
	case "add":
		return tx.AddMember(ctx, o.group, o.subject, o.version)
	default:
		return tx.RemoveMember(ctx, o.group, o.subject, o.version)
	}
}

// refsOf names what ops touch, as the server's handler does.
func refsOf(ops []dirOp) datastore.DirectoryRefs {
	var refs datastore.DirectoryRefs
	for _, o := range ops {
		switch o.kind {
		case "upsert", "deactivate":
			refs.Subjects = append(refs.Subjects, o.subject)
		case "group", "delete":
			refs.Groups = append(refs.Groups, o.group)
		default:
			refs.Members = append(refs.Members, datastore.DirectoryMember{Group: o.group, Subject: o.subject})
		}
	}
	return refs
}

func u(prefix string, i int) engine.Subject {
	return engine.Subject{Type: engine.User, ID: fmt.Sprintf("%s%03d", prefix, i)}
}

func g(prefix string, i int) string { return fmt.Sprintf("%s%02d", prefix, i) }

// seedOps are a tenant's state before the batch: users s000 to s199, live
// groups G00 to G19 each with ten of them, and deleted groups D0 to D4.
func seedOps() []dirOp {
	var ops []dirOp
	for i := range 200 {
		ops = append(ops, dirOp{kind: "upsert", subject: u("s", i), version: 5})
	}
	for i := range 20 {
		ops = append(ops, dirOp{kind: "group", group: g("G", i), name: "seed", version: 5})
	}
	for i := range 200 {
		ops = append(ops, dirOp{kind: "add", group: g("G", i%20), subject: u("s", i), version: 5})
	}
	for i := range 5 {
		ops = append(ops, dirOp{kind: "group", group: g("D", i), name: "gone", version: 4})
		ops = append(ops, dirOp{kind: "delete", group: g("D", i), version: 5})
	}
	return ops
}

// batchOps are 1,000 mixed changes over the seed: new and changed users,
// deactivations, new, renamed, restored and deleted groups, adds and
// removes, some of them no-ops, and stale changes.
func batchOps() []dirOp {
	var ops []dirOp
	for i := range 100 {
		ops = append(ops, dirOp{kind: "upsert", subject: u("n", i), name: "N", version: 6})
	}
	// Users and groups that no member change names, so Load must read them
	// from its own refs.
	for i := range 90 {
		ops = append(ops, dirOp{kind: "upsert", subject: u("s", i), name: "S", version: 6})
	}
	for i := range 10 {
		ops = append(ops, dirOp{kind: "upsert", subject: u("o", i), name: "O", version: 6})
	}
	for i := 100; i < 150; i++ {
		ops = append(ops, dirOp{kind: "deactivate", subject: u("s", i), version: 6})
	}
	for i := range 10 {
		ops = append(ops, dirOp{kind: "group", group: g("G", i), name: "renamed", version: 6})
		ops = append(ops, dirOp{kind: "group", group: g("N", i), name: "new", version: 6})
	}
	for i := range 5 {
		ops = append(ops, dirOp{kind: "group", group: g("D", i), name: "back", version: 6})
		ops = append(ops, dirOp{kind: "delete", group: g("G", 15+i), version: 6})
	}
	for i := range 100 {
		ops = append(ops, dirOp{kind: "add", group: g("N", i%10), subject: u("n", i), version: 6})
		ops = append(ops, dirOp{kind: "add", group: g("G", i%10), subject: u("n", i), version: 6})
		ops = append(ops, dirOp{kind: "add", group: g("D", i%5), subject: u("n", i), version: 6})
	}
	for i := 150; i < 200; i++ {
		ops = append(ops, dirOp{kind: "add", group: g("G", i%15), subject: u("s", i), version: 6})
	}
	for i := range 150 {
		ops = append(ops, dirOp{kind: "remove", group: g("G", i%20), subject: u("s", i), version: 6})
		ops = append(ops, dirOp{kind: "remove", group: g("N", i%10), subject: u("s", i), version: 6})
	}
	for i := 150; i < 200; i++ {
		ops = append(ops, dirOp{kind: "upsert", subject: u("s", i), name: "old", version: 1})
	}
	for i := range 15 {
		ops = append(ops, dirOp{kind: "remove", group: g("G", i), subject: u("s", i), version: 1})
	}
	for i := range 5 {
		ops = append(ops, dirOp{kind: "group", group: g("R", i), name: "alone", version: 6})
	}
	return ops
}

// A batch that loads first costs a fixed number of calls, at most one of
// each, whatever its size. The same batch without Load reads per change
// but leaves the same state and audit.
func TestDirectoryBatchCallsAreFixed(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	counter := &countingQueries{}
	counted := write.NewWriter(func(ctx context.Context, fn func(write.Queries) error) error {
		return s.write(ctx, func(q write.Queries) error {
			counter.real, counter.calls = q, map[string]int{}
			return fn(counter)
		})
	})
	batch := batchOps()
	if len(batch) != 1000 {
		t.Fatalf("the batch has %d changes, want 1,000", len(batch))
	}
	run := func(tenant string, ops []dirOp, loadFirst bool) map[datastore.DirectoryOutcome]int {
		t.Helper()
		outcomes := map[datastore.DirectoryOutcome]int{}
		if _, err := counted.WriteDirectory(ctx, tenant, datastore.Actor{ID: "directory"}, func(tx datastore.DirectoryTx) error {
			if loadFirst {
				if err := tx.Load(ctx, refsOf(ops)); err != nil {
					return err
				}
			}
			for i, o := range ops {
				outcome, err := o.apply(ctx, tx)
				if err != nil {
					return fmt.Errorf("change %d %+v: %w", i, o, err)
				}
				outcomes[outcome]++
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return outcomes
	}
	for _, tenant := range []string{"loaded", "plain"} {
		if _, _, err := s.EnsureTenant(ctx, tenant, nil, datastore.Actor{ID: "test"}); err != nil {
			t.Fatal(err)
		}
		run(tenant, seedOps(), false)
	}

	loaded := run("loaded", batch, true)
	for name, n := range counter.calls {
		if n > 1 {
			t.Errorf("%s ran %d times, want at most once", name, n)
		}
	}
	if counter.calls["GroupMembers"] != 0 {
		t.Error("the batch read a whole group")
	}

	plain := run("plain", batch, false)
	if counter.calls["DirectorySubjects"] < 2 {
		t.Errorf("without Load the subjects were read %d times, so the test proves nothing", counter.calls["DirectorySubjects"])
	}
	if fmt.Sprint(loaded) != fmt.Sprint(plain) || loaded[datastore.DirectoryApplied] == 0 || loaded[datastore.DirectoryStale] != 65 {
		t.Errorf("outcomes with Load %v, without %v, want the same with 65 stale", loaded, plain)
	}
	if a, b := tenantState(t, s, "loaded"), tenantState(t, s, "plain"); a != b {
		t.Errorf("state with Load differs from without:\n%s\n---\n%s", a, b)
	}

	// Membership changes that alter nothing write no membership statement
	// and bump nothing.
	var members []dirOp
	for _, o := range batch {
		if o.kind == "add" || o.kind == "remove" {
			members = append(members, o)
		}
	}
	run("loaded", members, true)
	for _, name := range []string{"AddMembers", "RemoveMembers", "ClearGroupMembers", "BumpTenant", "InsertAudits"} {
		if n := counter.calls[name]; n != 0 {
			t.Errorf("a batch that changes no membership called %s %d times", name, n)
		}
	}

	// A failed flush fails the write and leaves the tenant as it was.
	before := tenantState(t, s, "loaded")
	counter.fail = "PutDirectoryGroups"
	_, err = counted.WriteDirectory(ctx, "loaded", datastore.Actor{ID: "directory"}, func(tx datastore.DirectoryTx) error {
		if _, err := tx.UpsertSubject(ctx, datastore.SubjectSpec{Subject: u("f", 0)}, true, 7); err != nil {
			return err
		}
		_, err := tx.UpsertGroup(ctx, g("F", 0), "failed", 7)
		return err
	})
	counter.fail = ""
	if !errors.Is(err, errInjected) {
		t.Errorf("a write whose flush failed returned %v, want the failure", err)
	}
	if after := tenantState(t, s, "loaded"); after != before {
		t.Errorf("a failed flush changed the tenant:\n%s\n---\n%s", before, after)
	}
}

// A group restored and deleted again in one write gets a new deletion time.
// One deleted again without a restore keeps the time it was first deleted,
// and so does one whose creating and deleting call is sent again.
func TestDirectoryDeletedAt(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.EnsureTenant(ctx, "acme", nil, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	sync := func(ops ...dirOp) {
		t.Helper()
		if _, err := s.WriteDirectory(ctx, "acme", datastore.Actor{ID: "directory"}, func(tx datastore.DirectoryTx) error {
			for _, o := range ops {
				if _, err := o.apply(ctx, tx); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	deletedAt := func(externalID string) string {
		t.Helper()
		var at string
		if err := s.db.QueryRowContext(ctx, `SELECT deleted_at FROM groups WHERE tenant_id = 'acme' AND external_id = ?`, externalID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	sync(dirOp{kind: "group", group: "g1", name: "G", version: 1}, dirOp{kind: "delete", group: "g1", version: 2})
	first := deletedAt("g1")
	time.Sleep(5 * time.Millisecond)
	sync(dirOp{kind: "delete", group: "g1", version: 3})
	if again := deletedAt("g1"); again != first {
		t.Errorf("deleted again, deleted_at moved from %s to %s", first, again)
	}
	sync(dirOp{kind: "group", group: "g1", name: "G", version: 4}, dirOp{kind: "delete", group: "g1", version: 4})
	if again := deletedAt("g1"); again == first {
		t.Errorf("restored and deleted again, deleted_at stayed %s", first)
	}
	call := []dirOp{{kind: "group", group: "g2", name: "G", version: 5}, {kind: "delete", group: "g2", version: 5}}
	sync(call...)
	created := deletedAt("g2")
	time.Sleep(5 * time.Millisecond)
	sync(call...)
	if again := deletedAt("g2"); again != created {
		t.Errorf("a call that creates and deletes a group, sent again, moved deleted_at from %s to %s", created, again)
	}
}

var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// tenantState prints a tenant's subjects, directory groups, memberships and
// audit entries, with group ids blanked, so two tenants compare.
func tenantState(t *testing.T, s *Store, tenant string) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT type, id, source, active, coalesce(source_version, -1), coalesce(display_name, ''), coalesce(email, '')
		   FROM subjects WHERE tenant_id = ? ORDER BY type, id`,
		`SELECT external_id, name, coalesce(source_version, -1), deleted_at IS NOT NULL, ''
		   FROM groups WHERE tenant_id = ? AND source = 'directory' ORDER BY external_id`,
		`SELECT g.external_id, m.subject_type, m.subject_id, '', ''
		   FROM group_members m JOIN groups g ON g.id = m.group_id WHERE m.tenant_id = ? ORDER BY 1, 2, 3`,
		`SELECT operation, revision, actor, coalesce(before, ''), coalesce(after, '')
		   FROM audit_log WHERE tenant_id = ? ORDER BY id`,
	} {
		rows, err := s.db.QueryContext(t.Context(), q, tenant)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, vals...)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return uuidPattern.ReplaceAllString(b.String(), "id")
}
