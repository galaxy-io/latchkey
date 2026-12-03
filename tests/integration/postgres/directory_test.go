//go:build integration

package postgres_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres/sqlcgen"
	"github.com/galaxy-io/latchkey/engine"
)

// dirAudit is one audit row of a tenant, as stored.
type dirAudit struct {
	Operation     string
	Before, After []byte
}

func tenantAudit(t *testing.T, db *pgxpool.Pool, tenant string) []dirAudit {
	t.Helper()
	rows, err := db.Query(t.Context(), `SELECT operation, before, after FROM audit_log WHERE tenant_id = $1 ORDER BY id`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (dirAudit, error) {
		var a dirAudit
		err := row.Scan(&a.Operation, &a.Before, &a.After)
		return a, err
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// A 1,000-change batch, loaded first as the server does, applies in full
// and is audited in the order of its changes. A second batch deletes,
// renames and restores groups and removes members, so every set statement
// runs on real rows.
func TestDirectoryBatchOverPostgres(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dsn := appDSN(database(t, migratedTemplate))
	s, db := open(t, dsn), pool(t, dsn)
	tenant := uuid.NewString()
	if _, _, err := s.EnsureTenant(ctx, tenant, nil, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	user := func(i int) engine.Subject { return engine.Subject{Type: engine.User, ID: fmt.Sprintf("u%04d", i)} }
	group := func(i int) string { return fmt.Sprintf("g%03d", i) }
	actor := datastore.Actor{ID: "directory"}

	// 400 users with names that need quoting, 100 groups, 400 adds, and 100
	// removes of members added just before.
	type change struct {
		op, want string // the audit operation, and the id its payload names
		run      func(datastore.DirectoryTx) (datastore.DirectoryOutcome, error)
	}
	var (
		changes []change
		refs    datastore.DirectoryRefs
	)
	for i := range 400 {
		s := user(i)
		name := fmt.Sprintf(`Smith, "J" {%d}`, i)
		refs.Subjects = append(refs.Subjects, s)
		changes = append(changes, change{"subject.create", s.ID, func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.UpsertSubject(ctx, datastore.SubjectSpec{Subject: s, DisplayName: name, Email: name + "@example.com"}, true, 1)
		}})
	}
	for i := range 100 {
		id := group(i)
		refs.Groups = append(refs.Groups, id)
		changes = append(changes, change{"group.create", id, func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.UpsertGroup(ctx, id, fmt.Sprintf(`a,b "c" {%d}`, i), 1)
		}})
	}
	for i := range 400 {
		s, id := user(i), group(i%100)
		refs.Members = append(refs.Members, datastore.DirectoryMember{Group: id, Subject: s})
		changes = append(changes, change{"group.members", s.ID, func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.AddMember(ctx, id, s, 1)
		}})
	}
	for i := range 100 {
		s, id := user(i), group(i%100)
		changes = append(changes, change{"group.members", s.ID, func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.RemoveMember(ctx, id, s, 2)
		}})
	}
	if len(changes) != 1000 {
		t.Fatalf("%d changes, want 1,000", len(changes))
	}
	if _, err := s.WriteDirectory(ctx, tenant, actor, func(tx datastore.DirectoryTx) error {
		if err := tx.Load(ctx, refs); err != nil {
			return err
		}
		for i, c := range changes {
			if outcome, err := c.run(tx); err != nil || outcome != datastore.DirectoryApplied {
				return fmt.Errorf("change %d: %v, %w", i, outcome, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	entries := tenantAudit(t, db, tenant)
	entries = entries[len(entries)-1000:]
	for i, e := range entries {
		var p struct {
			ID         string `json:"id"`
			ExternalID string `json:"external_id"`
			Added      []struct {
				ID string `json:"id"`
			} `json:"added"`
			Removed []struct {
				ID string `json:"id"`
			} `json:"removed"`
		}
		if err := json.Unmarshal(e.After, &p); err != nil {
			t.Fatalf("entry %d after %s: %v", i, e.After, err)
		}
		named := p.ID
		switch {
		case e.Operation == "group.create":
			named = p.ExternalID
		case len(p.Added) == 1:
			named = p.Added[0].ID
		case len(p.Removed) == 1:
			named = p.Removed[0].ID
		}
		if e.Operation != changes[i].op || named != changes[i].want || e.Before != nil {
			t.Fatalf("entry %d = %s naming %s before %s, want %s naming %s and no before", i, e.Operation, named, e.Before, changes[i].op, changes[i].want)
		}
	}
	var name, email string
	if err := db.QueryRow(ctx, `SELECT display_name, email FROM subjects WHERE tenant_id = $1 AND id = 'u0007'`, tenant).Scan(&name, &email); err != nil ||
		name != `Smith, "J" {7}` || email != `Smith, "J" {7}@example.com` {
		t.Errorf("u0007 stored %q %q, %v", name, email, err)
	}
	var members int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM group_members WHERE tenant_id = $1`, tenant).Scan(&members); err != nil || members != 300 {
		t.Errorf("%d memberships, %v, want 300", members, err)
	}

	// Delete 50 groups with members, rename the rest, deactivate users and
	// remove members.
	deletedAt := func(id string) *time.Time {
		t.Helper()
		var at *time.Time
		if err := db.QueryRow(ctx, `SELECT deleted_at FROM groups WHERE tenant_id = $1 AND external_id = $2`, tenant, id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	write := func(fn func(tx datastore.DirectoryTx) error) {
		t.Helper()
		if _, err := s.WriteDirectory(ctx, tenant, actor, fn); err != nil {
			t.Fatal(err)
		}
	}
	write(func(tx datastore.DirectoryTx) error {
		for i := range 100 {
			var err error
			if i < 50 {
				_, err = tx.DeleteGroup(ctx, group(i), 3)
			} else {
				_, err = tx.UpsertGroup(ctx, group(i), fmt.Sprintf("renamed %d", i), 3)
			}
			if err != nil {
				return err
			}
		}
		for i := 100; i < 200; i++ {
			if _, err := tx.DeactivateSubject(ctx, user(i), 3); err != nil {
				return err
			}
			if _, err := tx.RemoveMember(ctx, group(i%100), user(i), 3); err != nil {
				return err
			}
		}
		return nil
	})
	if err := db.QueryRow(ctx, `SELECT count(*) FROM group_members WHERE tenant_id = $1`, tenant).Scan(&members); err != nil || members != 100 {
		t.Errorf("%d memberships after the deletes, %v, want 100", members, err)
	}
	first := deletedAt(group(0))
	if first == nil || deletedAt(group(50)) != nil {
		t.Fatalf("deleted_at of a deleted group %v, of a renamed one %v", first, deletedAt(group(50)))
	}
	// A delete sent again keeps when the group was deleted, and a restore
	// clears it.
	write(func(tx datastore.DirectoryTx) error {
		_, err := tx.DeleteGroup(ctx, group(0), 4)
		return err
	})
	if again := deletedAt(group(0)); again == nil || !again.Equal(*first) {
		t.Errorf("deleted_at after a second delete = %v, want %v", again, first)
	}
	write(func(tx datastore.DirectoryTx) error {
		_, err := tx.UpsertGroup(ctx, group(0), "back", 5)
		return err
	})
	if at := deletedAt(group(0)); at != nil {
		t.Errorf("a restored group has deleted_at %v", at)
	}
	// Restored and deleted again in one write, a group gets a new time.
	write(func(tx datastore.DirectoryTx) error {
		if _, err := tx.UpsertGroup(ctx, group(1), "back", 4); err != nil {
			return err
		}
		_, err := tx.DeleteGroup(ctx, group(1), 4)
		return err
	})
	if at := deletedAt(group(1)); at == nil || !at.After(*first) {
		t.Errorf("deleted_at after a restore and a delete in one write = %v, want after %v", at, first)
	}
	var version int64
	if err := db.QueryRow(ctx, `SELECT source_version FROM groups WHERE tenant_id = $1 AND external_id = $2`, tenant, group(0)).Scan(&version); err != nil || version != 5 {
		t.Errorf("source_version = %d, %v, want 5", version, err)
	}
}

// Every set statement accepts empty arrays and changes nothing, and audit
// entries store NULL for an instance write's tenant and an absent before or
// after.
func TestDirectorySetStatementsEdges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dsn := appDSN(database(t, migratedTemplate))
	s, db := open(t, dsn), pool(t, dsn)
	tenant := uuid.NewString()
	if _, _, err := s.EnsureTenant(ctx, tenant, nil, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	count := func() (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM subjects) + (SELECT count(*) FROM groups)
		                                 + (SELECT count(*) FROM group_members) + (SELECT count(*) FROM audit_log)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	q := sqlcgen.New(db)
	for name, run := range map[string]func() error{
		"DirectorySubjects": func() error {
			rows, err := q.DirectorySubjects(ctx, sqlcgen.DirectorySubjectsParams{TenantID: tenant, SubjectTypes: []string{}, SubjectIds: []string{}})
			if len(rows) != 0 {
				return fmt.Errorf("%d rows", len(rows))
			}
			return err
		},
		"DirectoryGroups": func() error {
			rows, err := q.DirectoryGroups(ctx, sqlcgen.DirectoryGroupsParams{TenantID: tenant, ExternalIds: []string{}})
			if len(rows) != 0 {
				return fmt.Errorf("%d rows", len(rows))
			}
			return err
		},
		"Memberships": func() error {
			rows, err := q.Memberships(ctx, sqlcgen.MembershipsParams{TenantID: tenant, GroupIds: []string{}, SubjectTypes: []string{}, SubjectIds: []string{}})
			if len(rows) != 0 {
				return fmt.Errorf("%d rows", len(rows))
			}
			return err
		},
		"PutDirectorySubjects": func() error {
			return q.PutDirectorySubjects(ctx, sqlcgen.PutDirectorySubjectsParams{
				TenantID: tenant, Types: []string{}, Ids: []string{}, Actives: []bool{}, SourceVersions: []int64{}, DisplayNames: []string{}, Emails: []string{},
			})
		},
		"PutDirectoryGroups": func() error {
			return q.PutDirectoryGroups(ctx, sqlcgen.PutDirectoryGroupsParams{
				TenantID: tenant, Ids: []string{}, Names: []string{}, ExternalIds: []string{}, SourceVersions: []int64{}, Deleted: []bool{}, KeepIds: []string{},
			})
		},
		"ClearGroupMembers": func() error {
			return q.ClearGroupMembers(ctx, sqlcgen.ClearGroupMembersParams{TenantID: tenant, GroupIds: []string{}})
		},
		"AddMembers": func() error {
			return q.AddMembers(ctx, sqlcgen.AddMembersParams{TenantID: tenant, GroupIds: []string{}, SubjectTypes: []string{}, SubjectIds: []string{}})
		},
		"RemoveMembers": func() error {
			return q.RemoveMembers(ctx, sqlcgen.RemoveMembersParams{TenantID: tenant, GroupIds: []string{}, SubjectTypes: []string{}, SubjectIds: []string{}})
		},
		"InsertAudits": func() error {
			return q.InsertAudits(ctx, sqlcgen.InsertAuditsParams{
				TenantIds: []string{}, Revisions: []int64{}, Actors: []string{}, Impersonators: []string{}, Operations: []string{}, Befores: []string{}, Afters: []string{},
			})
		},
	} {
		if err := run(); err != nil {
			t.Errorf("%s with empty arrays: %v", name, err)
		}
	}
	if after := count(); after != before {
		t.Errorf("empty set statements changed %d rows", after-before)
	}

	// An instance write is audited with a NULL tenant, and a create with a
	// NULL before.
	if _, err := s.WriteInstance(ctx, datastore.Actor{ID: "config"}, func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(ctx, map[string]engine.Subject{"d" + uuid.NewString()[:8]: {Type: engine.Service, ID: "x"}})
	}); err != nil {
		t.Fatal(err)
	}
	var nullTenant, nullBefore bool
	if err := db.QueryRow(ctx, `SELECT tenant_id IS NULL, before IS NULL FROM audit_log WHERE actor = 'config' ORDER BY id DESC LIMIT 1`).Scan(&nullTenant, &nullBefore); err != nil || !nullTenant || !nullBefore {
		t.Errorf("an instance entry stored tenant NULL %v and before NULL %v, %v", nullTenant, nullBefore, err)
	}

	// A delete's entry has a NULL after, an impersonator is stored, and JSON
	// with commas, quotes and braces is kept as sent.
	staff := datastore.Actor{ID: "user:derek", Impersonator: "staff:sam"}
	if _, err := s.WriteDirectory(ctx, tenant, staff, func(tx datastore.DirectoryTx) error {
		if _, err := tx.UpsertGroup(ctx, "x1", `a,b "c" {d}`, 1); err != nil {
			return err
		}
		_, err := tx.DeleteGroup(ctx, "x1", 2)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(ctx, `SELECT operation, coalesce(impersonator, ''), before, after FROM audit_log WHERE tenant_id = $1 AND actor = $2 ORDER BY id`, tenant, staff.ID)
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		Op, Impersonator string
		Before, After    []byte
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[entry])
	if err != nil {
		t.Fatal(err)
	}
	ops := make([]string, len(got))
	for i, e := range got {
		ops[i] = e.Op
		if e.Impersonator != staff.Impersonator {
			t.Errorf("%s impersonator = %q", e.Op, e.Impersonator)
		}
	}
	if !slices.Equal(ops, []string{"group.create", "group.delete"}) || got[0].Before != nil || got[1].After != nil {
		t.Fatalf("entries = %+v", got)
	}
	var g struct{ Name string }
	if err := json.Unmarshal(got[1].Before, &g); err != nil || g.Name != `a,b "c" {d}` {
		t.Errorf("the deleted group's name = %q, %v", g.Name, err)
	}

	// An empty display name and email, and an absent impersonator, store
	// NULL.
	if _, err := s.WriteDirectory(ctx, tenant, datastore.Actor{ID: "directory"}, func(tx datastore.DirectoryTx) error {
		_, err := tx.UpsertSubject(ctx, datastore.SubjectSpec{Subject: engine.Subject{Type: engine.User, ID: "plain"}}, true, 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var nullName, nullEmail, nullImpersonator bool
	if err := db.QueryRow(ctx, `SELECT display_name IS NULL, email IS NULL FROM subjects WHERE tenant_id = $1 AND id = 'plain'`, tenant).Scan(&nullName, &nullEmail); err != nil || !nullName || !nullEmail {
		t.Errorf("an empty name and email stored NULL %v and %v, %v", nullName, nullEmail, err)
	}
	if err := db.QueryRow(ctx, `SELECT impersonator IS NULL FROM audit_log WHERE tenant_id = $1 AND actor = 'directory' ORDER BY id DESC LIMIT 1`, tenant).Scan(&nullImpersonator); err != nil || !nullImpersonator {
		t.Errorf("an absent impersonator stored NULL %v, %v", nullImpersonator, err)
	}
}
