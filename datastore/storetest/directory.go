package storetest

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// mustDirectory runs fn as a directory write and checks it as checkChange
// does.
func (f *fixture) mustDirectory(t *testing.T, want uint64, fn func(datastore.DirectoryTx) error) {
	t.Helper()
	n := len(f.audits(t, f.tenant))
	rev, err := f.s.WriteDirectory(t.Context(), f.tenant, actor, fn)
	if err != nil {
		t.Fatal(err)
	}
	checkChange(t, f.rev, want, rev, f.audits(t, f.tenant)[n:])
	f.rev = rev
}

// directoryErr runs fn as a directory write and checks it fails with want
// and changes nothing.
func (f *fixture) directoryErr(t *testing.T, want error, fn func(datastore.DirectoryTx) error) {
	t.Helper()
	n := len(f.audits(t, f.tenant))
	if _, err := f.s.WriteDirectory(t.Context(), f.tenant, actor, fn); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	checkUnchanged(t, f.rev, f.revision(t), n, len(f.audits(t, f.tenant)))
}

// changed runs one DirectoryTx method and checks what it reports.
func changed(t *testing.T, want bool, call func() (bool, error)) error {
	t.Helper()
	got, err := call()
	if err == nil && got != want {
		t.Errorf("changed = %v, want %v", got, want)
	}
	return err
}

// directoryGroupID finds the group directory sync stored for externalID in
// the loaded tenant, which leaves deleted groups out.
func (f *fixture) directoryGroupID(t *testing.T, externalID string) (string, bool) {
	t.Helper()
	for id, g := range f.loadTenant(t).Groups {
		if g.ExternalID == externalID {
			return id, true
		}
	}
	return "", false
}

func testDirectorySubjects(t *testing.T, f *fixture) {
	ctx := t.Context()
	dana := datastore.SubjectSpec{Subject: user("dana"), DisplayName: "Dana", Email: "dana@corp.example"}
	upsert := func(spec datastore.SubjectSpec, version int64, want bool) func(datastore.DirectoryTx) error {
		return func(tx datastore.DirectoryTx) error {
			return changed(t, want, func() (bool, error) { return tx.UpsertSubject(ctx, spec, true, version) })
		}
	}
	f.mustDirectory(t, 1, upsert(dana, 5, true))
	want := engine.SubjectRecord{Subject: dana.Subject, Active: true, Source: engine.SubjectDirectory, DisplayName: "Dana", Email: "dana@corp.example"}
	if got := f.loadTenant(t).Subjects[dana.Subject]; got != want {
		t.Errorf("loaded subject = %+v, want %+v", got, want)
	}

	// The same change again, or an older one, alters nothing.
	f.mustDirectory(t, 0, upsert(dana, 5, false))
	f.mustDirectory(t, 0, upsert(datastore.SubjectSpec{Subject: dana.Subject, DisplayName: "Old"}, 4, false))

	// A newer change that alters nothing still stores its version, so an
	// older change arriving after it is skipped.
	f.mustDirectory(t, 0, upsert(dana, 7, false))
	f.mustDirectory(t, 0, upsert(datastore.SubjectSpec{Subject: dana.Subject, DisplayName: "Stale"}, 6, false))
	if got := f.loadTenant(t).Subjects[dana.Subject].DisplayName; got != "Dana" {
		t.Errorf("display name = %q after a stale change", got)
	}

	// Deactivating denies; reactivating restores.
	f.mustDirectory(t, 1, func(tx datastore.DirectoryTx) error {
		return changed(t, true, func() (bool, error) { return tx.DeactivateSubject(ctx, dana.Subject, 8) })
	})
	if d := f.check(t, dana.Subject, f.kind("pipeline"), engine.Read, ""); d.Allowed || d.Reason != engine.SubjectInactive {
		t.Errorf("a deactivated subject was not denied: %+v", d)
	}
	f.mustDirectory(t, 1, upsert(dana, 9, true))

	// Deactivating someone never seen stores them inactive, so they are not
	// let in as a just-in-time user.
	gone := user("gone")
	f.mustDirectory(t, 1, func(tx datastore.DirectoryTx) error {
		return changed(t, true, func() (bool, error) { return tx.DeactivateSubject(ctx, gone, 1) })
	})
	if d := f.check(t, gone, f.kind("pipeline"), engine.Read, ""); d.Allowed || d.Reason != engine.SubjectInactive {
		t.Errorf("a user the directory removed was not denied: %+v", d)
	}

	// Directory sync takes over a subject an Admin added, which then becomes
	// read only to management writes.
	manual := f.addSubject(t, "manual")
	f.mustDirectory(t, 1, upsert(datastore.SubjectSpec{Subject: manual}, 1, true))
	if got := f.loadTenant(t).Subjects[manual].Source; got != engine.SubjectDirectory {
		t.Errorf("source = %s, want directory", got)
	}
	f.wantErr(t, datastore.ErrReadOnly, func(tx datastore.TenantTx) error {
		_, err := tx.SetSubjectActive(ctx, manual, false)
		return err
	})

	f.directoryErr(t, datastore.ErrInvalid, upsert(datastore.SubjectSpec{Subject: engine.Subject{Type: "robot", ID: "r"}}, 1, false))
}

// upsertGroup upserts the directory group externalID and checks what it
// reports.
func (f *fixture) upsertGroup(t *testing.T, externalID, name string, version int64, want bool) func(datastore.DirectoryTx) error {
	return func(tx datastore.DirectoryTx) error {
		return changed(t, want, func() (bool, error) { return tx.UpsertGroup(t.Context(), externalID, name, version) })
	}
}

// member adds s to or removes s from the directory group externalID and
// checks what it reports.
func (f *fixture) member(t *testing.T, add bool, externalID string, s engine.Subject, version int64, want bool) func(datastore.DirectoryTx) error {
	return func(tx datastore.DirectoryTx) error {
		return changed(t, want, func() (bool, error) {
			if add {
				return tx.AddMember(t.Context(), externalID, s, version)
			}
			return tx.RemoveMember(t.Context(), externalID, s, version)
		})
	}
}

// deleteGroup deletes the directory group externalID and checks what it
// reports.
func (f *fixture) deleteGroup(t *testing.T, externalID string, version int64, want bool) func(datastore.DirectoryTx) error {
	return func(tx datastore.DirectoryTx) error {
		return changed(t, want, func() (bool, error) { return tx.DeleteGroup(t.Context(), externalID, version) })
	}
}

// members lists the loaded members of the directory group ext-eng, which
// the group cases sync, by id.
func (f *fixture) members(t *testing.T) []engine.Subject {
	t.Helper()
	var out []engine.Subject
	id, _ := f.directoryGroupID(t, "ext-eng")
	for s, groups := range f.loadTenant(t).Memberships {
		if slices.Contains(groups, id) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b engine.Subject) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func replaceMembers(t *testing.T, externalID string, subjects []engine.Subject, version int64, wantAdded, wantRemoved int) func(datastore.DirectoryTx) error {
	return func(tx datastore.DirectoryTx) error {
		added, removed, err := tx.ReplaceMembers(t.Context(), externalID, subjects, version)
		if err == nil && (added != wantAdded || removed != wantRemoved) {
			t.Errorf("replace = +%d -%d, want +%d -%d", added, removed, wantAdded, wantRemoved)
		}
		return err
	}
}

func testDirectoryGroups(t *testing.T, f *fixture) {
	ctx := t.Context()
	dana := f.addSubject(t, "dana")
	erin := f.addSubject(t, "erin")

	f.mustDirectory(t, 1, f.upsertGroup(t, "ext-eng", "Engineering", 10, true))
	id, ok := f.directoryGroupID(t, "ext-eng")
	if g := f.loadTenant(t).Groups[id]; !ok || g.Name != "Engineering" || g.Source != engine.GroupDirectory {
		t.Fatalf("loaded group = %+v", g)
	}
	f.mustDirectory(t, 0, f.upsertGroup(t, "ext-eng", "Engineering", 10, false))
	f.mustDirectory(t, 0, f.upsertGroup(t, "ext-eng", "Old name", 9, false))
	f.mustDirectory(t, 1, f.upsertGroup(t, "ext-eng", "Eng", 11, true))

	// Directory groups are read only to management writes.
	f.wantErr(t, datastore.ErrReadOnly, func(tx datastore.TenantTx) error { return tx.AddMembers(ctx, id, []engine.Subject{dana}) })

	f.mustDirectory(t, 1, f.member(t, true, "ext-eng", dana, 12, true))
	f.mustDirectory(t, 0, f.member(t, true, "ext-eng", dana, 13, false))
	f.mustDirectory(t, 0, f.member(t, false, "ext-eng", dana, 12, false)) // older than the add
	f.directoryErr(t, datastore.ErrNotFound, f.member(t, true, "ext-eng", user("nobody"), 14, false))
	if got := f.members(t); !slices.Equal(got, []engine.Subject{dana}) {
		t.Errorf("members = %v, want dana", got)
	}

	// A binding on the group grants to its members.
	f.mustWrite(t, 1, createBinding(t, datastore.BindingSpec{Role: "creator", MemberType: engine.MemberGroup, MemberID: id}))
	if d := f.check(t, dana, f.kind("pipeline"), engine.Update, "abc"); !d.Allowed {
		t.Error("a directory group binding does not grant to its member")
	}

	// A full membership is applied as a diff, repeats counted once.
	f.mustDirectory(t, 1, replaceMembers(t, "ext-eng", []engine.Subject{erin, erin}, 15, 1, 1))
	if got := f.members(t); !slices.Equal(got, []engine.Subject{erin}) {
		t.Errorf("members = %v, want erin", got)
	}
	f.mustDirectory(t, 0, replaceMembers(t, "ext-eng", []engine.Subject{dana}, 14, 0, 0))
	f.mustDirectory(t, 1, f.member(t, false, "ext-eng", erin, 16, true))
}

// Deleting grants nothing and drops the members. Recreating keeps the id,
// so the bindings come back, but no members until the directory adds them.
func testDirectoryGroupDeletes(t *testing.T, f *fixture) {
	erin := f.addSubject(t, "erin")
	f.mustDirectory(t, 1, func(tx datastore.DirectoryTx) error {
		if err := f.upsertGroup(t, "ext-eng", "Eng", 1, true)(tx); err != nil {
			return err
		}
		return f.member(t, true, "ext-eng", erin, 2, true)(tx)
	})
	id, _ := f.directoryGroupID(t, "ext-eng")
	f.mustWrite(t, 1, createBinding(t, datastore.BindingSpec{Role: "creator", MemberType: engine.MemberGroup, MemberID: id}))

	f.mustDirectory(t, 1, f.deleteGroup(t, "ext-eng", 3, true))
	if _, ok := f.directoryGroupID(t, "ext-eng"); ok {
		t.Error("a deleted group still loads")
	}
	if d := f.check(t, erin, f.kind("pipeline"), engine.Update, "abc"); d.Allowed {
		t.Error("a deleted group still grants")
	}
	f.mustDirectory(t, 0, f.deleteGroup(t, "ext-eng", 4, false))
	f.directoryErr(t, datastore.ErrNotFound, f.member(t, true, "ext-eng", erin, 5, false))
	f.mustDirectory(t, 0, f.member(t, false, "ext-eng", erin, 5, false))
	f.mustDirectory(t, 0, f.upsertGroup(t, "ext-eng", "Eng", 2, false)) // older than the delete

	f.mustDirectory(t, 1, f.upsertGroup(t, "ext-eng", "Eng", 6, true))
	if again, _ := f.directoryGroupID(t, "ext-eng"); again != id || len(f.members(t)) != 0 {
		t.Errorf("recreated group = %s with %v, want %s with no members", again, f.members(t), id)
	}
	f.mustDirectory(t, 1, f.member(t, true, "ext-eng", erin, 7, true))
	if d := f.check(t, erin, f.kind("pipeline"), engine.Update, "abc"); !d.Allowed {
		t.Error("a recreated group did not get its binding back")
	}
	f.mustDirectory(t, 0, f.deleteGroup(t, "ext-unknown", 1, false))
}

func testDirectoryGroupErrors(t *testing.T, f *fixture) {
	ctx := t.Context()
	dana := f.addSubject(t, "dana")
	f.mustDirectory(t, 1, f.upsertGroup(t, "ext-eng", "Eng", 1, true))
	for name, c := range map[string]struct {
		fn   func(datastore.DirectoryTx) error
		want error
	}{
		"no external id":       {f.upsertGroup(t, "", "Ops", 1, false), datastore.ErrInvalid},
		"a padded name":        {f.upsertGroup(t, "ext-ops", "Ops ", 1, false), datastore.ErrInvalid},
		"another group's name": {f.upsertGroup(t, "ext-ops", "Eng", 1, false), datastore.ErrConflict},
		"the Everyone name":    {f.upsertGroup(t, "ext-ops", "everyone", 1, false), datastore.ErrConflict},
		"an unknown group":     {f.member(t, true, "ext-none", dana, 1, false), datastore.ErrNotFound},
		"replace an unknown":   {replaceMembers(t, "ext-none", nil, 1, 0, 0), datastore.ErrNotFound},
		"replace with nobody":  {replaceMembers(t, "ext-eng", []engine.Subject{user("nobody")}, 2, 0, 0), datastore.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) { f.directoryErr(t, c.want, c.fn) })
	}

	// A failed change undoes the whole write, changes before it included.
	f.directoryErr(t, datastore.ErrNotFound, func(tx datastore.DirectoryTx) error {
		if _, err := tx.UpsertGroup(ctx, "ext-ops", "Ops", 1); err != nil {
			return err
		}
		_, err := tx.AddMember(ctx, "ext-ops", user("nobody"), 2)
		return err
	})
	if _, ok := f.directoryGroupID(t, "ext-ops"); ok {
		t.Error("a failed write left its group")
	}
}

func testDirectoryUnprovisioned(t *testing.T, f *fixture) {
	for _, id := range []string{newTenantID(), "not valid"} {
		_, err := f.s.WriteDirectory(t.Context(), id, actor, func(datastore.DirectoryTx) error { return nil })
		if !errors.Is(err, datastore.ErrTenantNotProvisioned) {
			t.Errorf("WriteDirectory(%q) = %v, want ErrTenantNotProvisioned", id, err)
		}
	}
}
