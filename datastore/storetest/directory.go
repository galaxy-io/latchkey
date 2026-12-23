package storetest

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Directory checks a backend keeps the DirectoryWriter contract. s must be
// migrated. Each case uses its own tenant and domain, as Writes does.
func Directory(t *testing.T, s datastore.Store, audits AuditFunc) {
	cases := map[string]func(*testing.T, *fixture){
		"subjects":                testDirectorySubjects,
		"subject adoption":        testDirectoryAdoption,
		"deactivation":            testDirectoryDeactivation,
		"services":                testDirectoryServices,
		"groups":                  testDirectoryGroups,
		"deleted groups":          testDirectoryDeletedGroups,
		"members":                 testDirectoryMembers,
		"replace":                 testDirectoryReplace,
		"replace audit split":     testDirectoryReplaceAuditSplit,
		"resend":                  testDirectoryResend,
		"version raise":           testDirectoryVersionRaise,
		"revision rule":           testDirectoryRevisionRule,
		"audit payloads":          testDirectoryAudit,
		"no last-Admin guard":     testDirectoryNoLastAdmin,
		"tenant isolation":        testDirectoryTenantIsolation,
		"unprovisioned tenant":    testDirectoryUnprovisioned,
		"invalid before stale":    testDirectoryInvalid,
		"manual groups untouched": testDirectoryManualGroups,
		"working set":             testDirectoryWorkingSet,
		"load changes no result":  testDirectoryLoadEquivalence,
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) { test(t, newFixture(t, s, audits)) })
	}
}

// dirChange is one DirectoryTx call.
type dirChange func(datastore.DirectoryTx) (datastore.DirectoryOutcome, error)

func upsertSubject(t *testing.T, spec datastore.SubjectSpec, active bool, v int64) dirChange {
	return func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		return tx.UpsertSubject(t.Context(), spec, active, v)
	}
}

func upsertUser(t *testing.T, id string, active bool, v int64) dirChange {
	return upsertSubject(t, datastore.SubjectSpec{Subject: user(id)}, active, v)
}

func deactivate(t *testing.T, s engine.Subject, v int64) dirChange {
	return func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		return tx.DeactivateSubject(t.Context(), s, v)
	}
}

func upsertGroup(t *testing.T, externalID, name string, v int64) dirChange {
	return func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		return tx.UpsertGroup(t.Context(), externalID, name, v)
	}
}

func deleteGroup(t *testing.T, externalID string, v int64) dirChange {
	return func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		return tx.DeleteGroup(t.Context(), externalID, v)
	}
}

func addMember(t *testing.T, externalID string, s engine.Subject, v int64) dirChange {
	return func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		return tx.AddMember(t.Context(), externalID, s, v)
	}
}

func removeMember(t *testing.T, externalID string, s engine.Subject, v int64) dirChange {
	return func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		return tx.RemoveMember(t.Context(), externalID, s, v)
	}
}

// replaced is what one ReplaceMembers call reported.
type replaced struct {
	added, removed int
	stale          bool
}

// replace runs ReplaceMembers and keeps what it reported in got.
func replace(t *testing.T, externalID string, subjects []engine.Subject, v int64, got *replaced) dirChange {
	return func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		var err error
		got.added, got.removed, got.stale, err = tx.ReplaceMembers(t.Context(), externalID, subjects, v)
		return datastore.DirectoryUnchanged, err
	}
}

// sync runs changes as one directory write, checks it as mustWrite does, and
// returns each change's outcome.
func (f *fixture) sync(t *testing.T, want uint64, changes ...dirChange) []datastore.DirectoryOutcome {
	t.Helper()
	n := len(f.audits(t, f.tenant))
	var got []datastore.DirectoryOutcome
	rev, err := f.s.WriteDirectory(t.Context(), f.tenant, actor, func(tx datastore.DirectoryTx) error {
		for _, c := range changes {
			o, err := c(tx)
			if err != nil {
				return err
			}
			got = append(got, o)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	checkChange(t, f.rev, want, rev, f.audits(t, f.tenant)[n:])
	f.rev = rev
	return got
}

// syncOne runs one change as its own write and checks its outcome. Only an
// applied change bumps the revision.
func (f *fixture) syncOne(t *testing.T, want datastore.DirectoryOutcome, c dirChange) {
	t.Helper()
	var bump uint64
	if want == datastore.DirectoryApplied {
		bump = 1
	}
	if got := f.sync(t, bump, c); got[0] != want {
		t.Fatalf("outcome = %d, want %d", got[0], want)
	}
}

// syncErr runs changes as one directory write and checks it fails with want
// and changes nothing, as wantErr does.
func (f *fixture) syncErr(t *testing.T, want error, changes ...dirChange) {
	t.Helper()
	n := len(f.audits(t, f.tenant))
	before := policyOf(t, f.s, f.tenant)
	_, err := f.s.WriteDirectory(t.Context(), f.tenant, actor, func(tx datastore.DirectoryTx) error {
		for _, c := range changes {
			if _, err := c(tx); err != nil {
				return err
			}
		}
		return nil
	})
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	checkUnchanged(t, f.rev, f.revision(t), n, len(f.audits(t, f.tenant)))
	checkSamePolicy(t, before, policyOf(t, f.s, f.tenant))
}

// subject reads a stored subject, or reports it is not stored.
func (f *fixture) subject(t *testing.T, s engine.Subject) (datastore.Subject, bool) {
	t.Helper()
	var (
		got datastore.Subject
		err error
	)
	read(t, f.s, f.tenant, func(tx datastore.TenantReadTx) error {
		got, err = tx.GetSubject(t.Context(), s)
		if errors.Is(err, datastore.ErrNotFound) {
			return nil
		}
		return err
	})
	return got, err == nil
}

// dirGroup finds the directory group with externalID, unless it is deleted.
func (f *fixture) dirGroup(t *testing.T, externalID string) (datastore.Group, bool) {
	t.Helper()
	for _, g := range policyOf(t, f.s, f.tenant).Groups {
		if g.Source == datastore.GroupDirectory && g.ExternalID == externalID {
			return g, true
		}
	}
	return datastore.Group{}, false
}

func (f *fixture) mustDirGroup(t *testing.T, externalID string) datastore.Group {
	t.Helper()
	g, ok := f.dirGroup(t, externalID)
	if !ok {
		t.Fatalf("directory group %s not found", externalID)
	}
	return g
}

// members lists a group's members as the snapshot loads them, in id order.
func (f *fixture) members(t *testing.T, groupID string) []engine.Subject {
	t.Helper()
	var out []engine.Subject
	for s, groups := range f.loadTenant(t).Memberships {
		if slices.Contains(groups, groupID) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b engine.Subject) int { return strings.Compare(a.String(), b.String()) })
	return out
}

func (f *fixture) bind(t *testing.T, role string, memberType engine.MemberType, memberID string) datastore.Binding {
	t.Helper()
	var b datastore.Binding
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		b, err = tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: role, MemberType: memberType, MemberID: memberID})
		return err
	})
	return b
}

// newAudits returns the tenant's audit entries written since n, oldest first.
func (f *fixture) newAudits(t *testing.T, n int) []datastore.AuditEntry {
	t.Helper()
	var entries []datastore.AuditEntry
	read(t, f.s, f.tenant, func(tx datastore.TenantReadTx) error {
		var err error
		entries, _, err = tx.ListAudit(t.Context(), datastore.AuditFilter{}, datastore.Page{Limit: 100000})
		return err
	})
	slices.Reverse(entries)
	return entries[n:]
}

func (f *fixture) auditCount(t *testing.T) int {
	t.Helper()
	return len(f.audits(t, f.tenant))
}

func wantSubject(t *testing.T, f *fixture, want datastore.Subject) {
	t.Helper()
	got, ok := f.subject(t, want.Subject)
	if !ok || got != want {
		t.Fatalf("stored subject = %+v (found %v), want %+v", got, ok, want)
	}
}

func directoryUser(id string, active bool, name, email string) datastore.Subject {
	return datastore.Subject{
		SubjectRecord: engine.SubjectRecord{Subject: user(id), Active: active},
		Source:        datastore.SubjectDirectory, DisplayName: name, Email: email,
	}
}

func testDirectorySubjects(t *testing.T, f *fixture) {
	spec := datastore.SubjectSpec{Subject: user("derek"), DisplayName: "Derek", Email: "derek@example.com"}
	f.syncOne(t, datastore.DirectoryApplied, upsertSubject(t, spec, true, 1))
	wantSubject(t, f, directoryUser("derek", true, "Derek", "derek@example.com"))

	// The repeat and the same record at the same or a newer version alter
	// nothing. The newer version is stored all the same.
	f.syncOne(t, datastore.DirectoryUnchanged, upsertSubject(t, spec, true, 1))
	f.syncOne(t, datastore.DirectoryUnchanged, upsertSubject(t, spec, true, 3))
	f.syncOne(t, datastore.DirectoryStale, upsertSubject(t, datastore.SubjectSpec{Subject: spec.Subject, DisplayName: "Old"}, true, 2))
	wantSubject(t, f, directoryUser("derek", true, "Derek", "derek@example.com"))

	// The same version applies, and an empty name or email clears it.
	f.syncOne(t, datastore.DirectoryApplied, upsertSubject(t, datastore.SubjectSpec{Subject: spec.Subject, DisplayName: "D"}, true, 3))
	wantSubject(t, f, directoryUser("derek", true, "D", ""))
	f.syncOne(t, datastore.DirectoryApplied, upsertUser(t, "derek", true, 4))
	wantSubject(t, f, directoryUser("derek", true, "", ""))

	// active left false deactivates, and an older change cannot undo it.
	f.syncOne(t, datastore.DirectoryApplied, upsertUser(t, "derek", false, 5))
	wantSubject(t, f, directoryUser("derek", false, "", ""))
	f.syncOne(t, datastore.DirectoryStale, upsertUser(t, "derek", true, 4))
	f.syncOne(t, datastore.DirectoryStale, deactivate(t, user("derek"), 4))
	wantSubject(t, f, directoryUser("derek", false, "", ""))
}

// A user saved by a check or added by an Admin becomes a directory subject
// and keeps its bindings and memberships. The read-only rule then holds.
func testDirectoryAdoption(t *testing.T, f *fixture) {
	jit, manual := user("jit"), f.addSubject(t, "manual")
	if _, err := f.s.SaveJITSubject(t.Context(), f.tenant, jit); err != nil {
		t.Fatal(err)
	}
	var g datastore.Group
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		if g, err = tx.CreateGroup(t.Context(), "team"); err != nil {
			return err
		}
		if err := tx.AddMembers(t.Context(), g.ID, []engine.Subject{jit, manual}); err != nil {
			return err
		}
		_, err = tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "creator", MemberType: engine.MemberUser, MemberID: jit.ID})
		return err
	})
	before := f.loadTenant(t)

	f.syncOne(t, datastore.DirectoryApplied, upsertUser(t, "jit", true, 1))
	f.syncOne(t, datastore.DirectoryApplied, upsertUser(t, "manual", true, 1))
	wantSubject(t, f, directoryUser("jit", true, "", ""))
	wantSubject(t, f, directoryUser("manual", true, "", ""))
	after := f.loadTenant(t)
	if !reflect.DeepEqual(before.Memberships, after.Memberships) || len(before.Bindings) != len(after.Bindings) {
		t.Errorf("adoption changed memberships or bindings:\nbefore %+v %+v\nafter  %+v %+v", before.Memberships, before.Bindings, after.Memberships, after.Bindings)
	}
	if d := f.check(t, jit, f.kind("pipeline"), engine.Update, "p1"); !d.Allowed {
		t.Error("an adopted user lost its binding")
	}
	// Deactivating adopts too, so an Admin cannot switch the user back on.
	off := f.addSubject(t, "off")
	f.syncOne(t, datastore.DirectoryApplied, deactivate(t, off, 1))
	wantSubject(t, f, directoryUser("off", false, "", ""))
	// A user an Admin already switched off is taken over all the same.
	gone := f.addSubject(t, "gone")
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		_, err := tx.SetSubjectActive(t.Context(), gone, false)
		return err
	})
	n := f.auditCount(t)
	f.syncOne(t, datastore.DirectoryApplied, deactivate(t, gone, 1))
	adopted := []byte(`{"type":"user","id":"gone","active":false,"source":"directory"}`)
	if got := f.newAudits(t, n); len(got) != 1 || got[0].Operation != "subject.update" || !sameJSON(t, got[0].After, adopted) {
		t.Errorf("taking over an inactive user audited %+v, want one subject.update to a directory user", got)
	}
	for _, s := range []engine.Subject{jit, manual, off, gone} {
		f.wantErr(t, datastore.ErrReadOnly, func(tx datastore.TenantTx) error {
			_, err := tx.SetSubjectActive(t.Context(), s, false)
			return err
		})
	}
}

func testDirectoryDeactivation(t *testing.T, f *fixture) {
	// A user never seen is stored inactive, so a check cannot create it.
	ghost := user("ghost")
	n := f.auditCount(t)
	f.syncOne(t, datastore.DirectoryApplied, deactivate(t, ghost, 1))
	if got := f.newAudits(t, n); len(got) != 1 || got[0].Operation != "subject.create" {
		t.Errorf("deactivating an unknown user audited %+v, want one subject.create", got)
	}
	wantSubject(t, f, directoryUser("ghost", false, "", ""))
	if saved, err := f.s.SaveJITSubject(t.Context(), f.tenant, ghost); err != nil || saved {
		t.Fatalf("SaveJITSubject = %v, %v, want the stored user left alone", saved, err)
	}
	if d := f.check(t, ghost, f.kind("pipeline"), engine.Read, ""); d.Allowed || d.Reason != engine.SubjectInactive {
		t.Errorf("a user the directory deactivated was not denied: %+v", d)
	}

	// Deactivation keeps bindings and memberships, and an upsert with
	// active true restores the user's access.
	f.sync(t, 1, upsertUser(t, "derek", true, 1), upsertGroup(t, "g1", "Eng", 1), addMember(t, "g1", user("derek"), 1))
	g := f.mustDirGroup(t, "g1")
	f.bind(t, "creator", engine.MemberGroup, g.ID)
	if d := f.check(t, user("derek"), f.kind("pipeline"), engine.Update, "p1"); !d.Allowed {
		t.Fatal("the group binding does not grant before deactivation")
	}
	f.syncOne(t, datastore.DirectoryApplied, deactivate(t, user("derek"), 2))
	f.syncOne(t, datastore.DirectoryUnchanged, deactivate(t, user("derek"), 2))
	f.syncOne(t, datastore.DirectoryStale, deactivate(t, user("derek"), 1))
	if d := f.check(t, user("derek"), f.kind("pipeline"), engine.Update, "p1"); d.Allowed || d.Reason != engine.SubjectInactive {
		t.Errorf("a deactivated user was not denied: %+v", d)
	}
	if got := f.members(t, g.ID); !slices.Equal(got, []engine.Subject{user("derek")}) {
		t.Errorf("members after deactivation = %v", got)
	}
	f.syncOne(t, datastore.DirectoryApplied, upsertUser(t, "derek", true, 3))
	if d := f.check(t, user("derek"), f.kind("pipeline"), engine.Update, "p1"); !d.Allowed {
		t.Errorf("reactivation did not restore access: %+v", d)
	}

	// Deactivation keeps the name and email.
	erin := datastore.SubjectSpec{Subject: user("erin"), DisplayName: "Erin", Email: "erin@example.com"}
	f.syncOne(t, datastore.DirectoryApplied, upsertSubject(t, erin, true, 1))
	f.syncOne(t, datastore.DirectoryApplied, deactivate(t, erin.Subject, 2))
	wantSubject(t, f, directoryUser("erin", false, "Erin", "erin@example.com"))
}

// A service is synced as a user is: created, given access through a group,
// taken over from an Admin and deactivated.
func testDirectoryServices(t *testing.T, f *fixture) {
	service := func(id string) engine.Subject { return engine.Subject{Type: engine.Service, ID: id} }
	stored := func(id string, active bool, name string) datastore.Subject {
		return datastore.Subject{
			SubjectRecord: engine.SubjectRecord{Subject: service(id), Active: active},
			Source:        datastore.SubjectDirectory, DisplayName: name,
		}
	}
	ci := datastore.SubjectSpec{Subject: service("ci"), DisplayName: "CI"}
	may := func(id string) engine.Decision {
		return f.check(t, service(id), f.kind("pipeline"), engine.Update, "p1")
	}

	f.syncOne(t, datastore.DirectoryApplied, upsertSubject(t, ci, true, 1))
	f.syncOne(t, datastore.DirectoryUnchanged, upsertSubject(t, ci, true, 1))
	wantSubject(t, f, stored("ci", true, "CI"))
	if d := may("ci"); d.Allowed || d.Reason != engine.NoBinding {
		t.Errorf("a synced service in no group = %+v, want denied: services are not in Everyone", d)
	}
	// A user with the same id is somebody else.
	f.syncOne(t, datastore.DirectoryApplied, upsertUser(t, "ci", true, 1))
	f.sync(t, 1, upsertGroup(t, "g1", "Eng", 2), addMember(t, "g1", ci.Subject, 2))
	f.bind(t, "creator", engine.MemberGroup, f.mustDirGroup(t, "g1").ID)
	if !may("ci").Allowed {
		t.Error("the group's role does not reach the service")
	}
	if d := f.check(t, user("ci"), f.kind("pipeline"), engine.Update, "p1"); d.Allowed {
		t.Errorf("the group's role reaches a user with the service's id: %+v", d)
	}

	f.syncOne(t, datastore.DirectoryApplied, deactivate(t, ci.Subject, 3))
	f.syncOne(t, datastore.DirectoryStale, upsertSubject(t, ci, true, 2))
	wantSubject(t, f, stored("ci", false, "CI"))
	if d := may("ci"); d.Allowed || d.Reason != engine.SubjectInactive {
		t.Errorf("a deactivated service = %+v, want denied as inactive", d)
	}

	// One an Admin added becomes the directory's, and an Admin can no longer
	// change it.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		_, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: service("manual"), DisplayName: "By hand"})
		return err
	})
	f.syncOne(t, datastore.DirectoryApplied, upsertSubject(t, datastore.SubjectSpec{Subject: service("manual"), DisplayName: "Synced"}, true, 1))
	wantSubject(t, f, stored("manual", true, "Synced"))
	f.wantErr(t, datastore.ErrReadOnly, func(tx datastore.TenantTx) error {
		_, err := tx.SetSubjectActive(t.Context(), service("manual"), false)
		return err
	})

	// One never seen is stored inactive.
	f.syncOne(t, datastore.DirectoryApplied, deactivate(t, service("ghost"), 1))
	wantSubject(t, f, stored("ghost", false, ""))
}

func testDirectoryGroups(t *testing.T, f *fixture) {
	n := f.auditCount(t)
	f.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "x1", "Eng", 1))
	g := f.mustDirGroup(t, "x1")
	if g.Name != "Eng" || g.Builtin {
		t.Errorf("created group = %+v", g)
	}
	f.syncOne(t, datastore.DirectoryUnchanged, upsertGroup(t, "x1", "Eng", 1))
	f.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "x1", " Engineering ", 2))
	f.syncOne(t, datastore.DirectoryStale, upsertGroup(t, "x1", "Old", 1))
	if got := f.mustDirGroup(t, "x1"); got.ID != g.ID || got.Name != " Engineering " {
		t.Errorf("renamed group = %+v, want %s named as sent", got, g.ID)
	}
	ops := func() []string {
		audits := f.newAudits(t, n)
		out := make([]string, 0, len(audits))
		for _, e := range audits {
			out = append(out, e.Operation)
		}
		return out
	}
	if got := ops(); !slices.Equal(got, []string{"group.create", "group.rename"}) {
		t.Errorf("audited %v", got)
	}

	// Two directory groups may share a name, and so may a manual group.
	f.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "x2", " Engineering ", 1))
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(t.Context(), "Engineering")
		return err
	})
	f.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "x3", "Engineering", 1))
	if other := f.mustDirGroup(t, "x2"); other.ID == g.ID {
		t.Error("a second external id reused the first group")
	}
}

// A deleted group grants nothing but keeps its bindings, and comes back
// empty.
func testDirectoryDeletedGroups(t *testing.T, f *fixture) {
	derek := user("derek")
	f.sync(t, 1, upsertUser(t, "derek", true, 1), upsertGroup(t, "x1", "Eng", 1), addMember(t, "x1", derek, 1))
	g := f.mustDirGroup(t, "x1")
	b := f.bind(t, "creator", engine.MemberGroup, g.ID)
	if d := f.check(t, derek, f.kind("pipeline"), engine.Update, "p1"); !d.Allowed {
		t.Fatal("the group binding does not grant")
	}

	f.syncOne(t, datastore.DirectoryApplied, deleteGroup(t, "x1", 2))
	if d := f.check(t, derek, f.kind("pipeline"), engine.Update, "p1"); d.Allowed {
		t.Error("a deleted group still grants")
	}
	if _, ok := f.dirGroup(t, "x1"); ok {
		t.Error("a deleted group is still listed")
	}
	if bs := policyOf(t, f.s, f.tenant).Bindings; !slices.ContainsFunc(bs, func(x datastore.Binding) bool { return x.ID == b.ID }) {
		t.Error("a deleted group's binding is gone")
	}
	f.wantErr(t, datastore.ErrInvalid, createBinding(t, datastore.BindingSpec{Role: "viewer", MemberType: engine.MemberGroup, MemberID: g.ID}))
	f.syncOne(t, datastore.DirectoryUnchanged, deleteGroup(t, "x1", 2))
	f.syncOne(t, datastore.DirectoryUnchanged, deleteGroup(t, "unknown", 1))
	f.syncOne(t, datastore.DirectoryStale, deleteGroup(t, "x1", 1))
	f.syncOne(t, datastore.DirectoryStale, upsertGroup(t, "x1", "Eng", 1))

	// An Admin can still delete the binding of a deleted group.
	f.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "x9", "Spare", 1))
	spare := f.bind(t, "viewer", engine.MemberGroup, f.mustDirGroup(t, "x9").ID)
	f.syncOne(t, datastore.DirectoryApplied, deleteGroup(t, "x9", 2))
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error { return tx.DeleteBinding(t.Context(), spare.ID) })

	// A restore brings the group back with its id and bindings and no
	// members, so it still grants nothing.
	n := f.auditCount(t)
	f.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "x1", "Eng", 3))
	if got := f.mustDirGroup(t, "x1"); got.ID != g.ID {
		t.Errorf("restored group %s, want %s", got.ID, g.ID)
	}
	if got := f.members(t, g.ID); len(got) != 0 {
		t.Errorf("a restored group has members %v", got)
	}
	if d := f.check(t, derek, f.kind("pipeline"), engine.Update, "p1"); d.Allowed {
		t.Error("a restored group grants before its members are sent")
	}
	if got := f.newAudits(t, n); len(got) != 1 || got[0].Operation != "group.restore" {
		t.Errorf("restore audited %+v", got)
	}
}

func testDirectoryMembers(t *testing.T, f *fixture) {
	derek, svc := user("derek"), engine.Subject{Type: engine.Service, ID: "ci"}
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		_, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: svc})
		return err
	})
	f.sync(t, 1, upsertUser(t, "derek", false, 1), upsertGroup(t, "x1", "Eng", 1))
	g := f.mustDirGroup(t, "x1")

	// Adding needs the group and the subject. An inactive subject and a
	// service can be added.
	f.syncErr(t, datastore.ErrNotFound, addMember(t, "unknown", derek, 1))
	f.syncErr(t, datastore.ErrNotFound, addMember(t, "x1", user("nobody"), 1))
	f.syncOne(t, datastore.DirectoryApplied, addMember(t, "x1", derek, 1))
	f.syncOne(t, datastore.DirectoryUnchanged, addMember(t, "x1", derek, 1))
	f.syncOne(t, datastore.DirectoryApplied, addMember(t, "x1", svc, 2))
	if got := f.members(t, g.ID); !slices.Equal(got, []engine.Subject{svc, derek}) {
		t.Errorf("members = %v", got)
	}

	// Removing what is not there is a skip that still raises the version.
	f.syncOne(t, datastore.DirectoryUnchanged, removeMember(t, "unknown", derek, 9))
	f.syncOne(t, datastore.DirectoryUnchanged, removeMember(t, "x1", user("nobody"), 3))
	f.syncOne(t, datastore.DirectoryStale, addMember(t, "x1", derek, 2))
	f.syncOne(t, datastore.DirectoryApplied, removeMember(t, "x1", derek, 4))
	f.syncOne(t, datastore.DirectoryUnchanged, removeMember(t, "x1", derek, 4))
	f.syncOne(t, datastore.DirectoryStale, removeMember(t, "x1", svc, 3))
	if got := f.members(t, g.ID); !slices.Equal(got, []engine.Subject{svc}) {
		t.Errorf("members = %v", got)
	}

	// A deleted group: an add at the delete's own version came before it in
	// the same call, so it is unchanged. A newer add is not found, an older
	// one is stale, and a removal is a skip.
	f.syncOne(t, datastore.DirectoryApplied, deleteGroup(t, "x1", 5))
	f.syncOne(t, datastore.DirectoryUnchanged, addMember(t, "x1", derek, 5))
	f.syncErr(t, datastore.ErrNotFound, addMember(t, "x1", derek, 6))
	f.syncOne(t, datastore.DirectoryStale, addMember(t, "x1", derek, 4))
	f.syncOne(t, datastore.DirectoryUnchanged, removeMember(t, "x1", svc, 6))
	f.syncOne(t, datastore.DirectoryStale, upsertGroup(t, "x1", "Eng", 5))
}

func testDirectoryReplace(t *testing.T, f *fixture) {
	a, b, c := user("a"), user("b"), user("c")
	f.sync(t, 1, upsertUser(t, "a", true, 1), upsertUser(t, "b", true, 1), upsertUser(t, "c", true, 1),
		upsertGroup(t, "x1", "Eng", 1), addMember(t, "x1", a, 1), addMember(t, "x1", b, 1))
	g := f.mustDirGroup(t, "x1")

	var got replaced
	f.sync(t, 1, replace(t, "x1", []engine.Subject{b, c, c}, 2, &got))
	if got != (replaced{added: 1, removed: 1}) {
		t.Errorf("replace = %+v, want 1 added and 1 removed", got)
	}
	if m := f.members(t, g.ID); !slices.Equal(m, []engine.Subject{b, c}) {
		t.Errorf("members = %v", m)
	}
	f.sync(t, 0, replace(t, "x1", []engine.Subject{c, b}, 2, &got))
	if got != (replaced{}) {
		t.Errorf("a repeated replace = %+v, want nothing", got)
	}
	f.sync(t, 0, replace(t, "x1", []engine.Subject{a}, 1, &got))
	if !got.stale || got.added != 0 || got.removed != 0 {
		t.Errorf("an older replace = %+v, want stale", got)
	}
	if m := f.members(t, g.ID); !slices.Equal(m, []engine.Subject{b, c}) {
		t.Errorf("a stale replace changed the members to %v", m)
	}

	// A subject that does not exist rolls the whole write back.
	f.syncErr(t, datastore.ErrNotFound, upsertUser(t, "d", true, 1), replace(t, "x1", []engine.Subject{a, user("nobody")}, 3, &got))
	f.syncErr(t, datastore.ErrNotFound, replace(t, "unknown", []engine.Subject{a}, 3, &got))

	f.sync(t, 1, replace(t, "x1", nil, 3, &got))
	if got != (replaced{removed: 2}) || len(f.members(t, g.ID)) != 0 {
		t.Errorf("an empty replace = %+v, members %v", got, f.members(t, g.ID))
	}
	f.syncOne(t, datastore.DirectoryApplied, deleteGroup(t, "x1", 4))
	f.syncErr(t, datastore.ErrNotFound, replace(t, "x1", []engine.Subject{a}, 5, &got))
	f.sync(t, 0, replace(t, "x1", []engine.Subject{a}, 4, &got))
	if got != (replaced{}) {
		t.Errorf("a replace at the delete's own version = %+v, want nothing changed", got)
	}
	f.sync(t, 0, replace(t, "x1", []engine.Subject{a}, 3, &got))
	if !got.stale {
		t.Error("an older replace of a deleted group is not stale")
	}
}

// A replace that changes more than 1,000 members is audited in entries of
// at most 1,000 subjects.
func testDirectoryReplaceAuditSplit(t *testing.T, f *fixture) {
	const n = 1500
	subjects := make([]engine.Subject, n)
	changes := make([]dirChange, 0, 1+n)
	changes = append(changes, upsertGroup(t, "big", "Big", 1))
	for i := range subjects {
		subjects[i] = user(fmt.Sprintf("u%04d", i))
		changes = append(changes, upsertUser(t, subjects[i].ID, true, 1))
	}
	f.sync(t, 1, changes...)
	before := f.auditCount(t)
	var got replaced
	f.sync(t, 1, replace(t, "big", subjects, 2, &got))
	if got.added != n {
		t.Fatalf("replace added %d, want %d", got.added, n)
	}
	entries := f.newAudits(t, before)
	sizes := make([]int, 0, len(entries))
	for _, e := range entries {
		var p struct{ Added, Removed []json.RawMessage }
		if err := json.Unmarshal(e.After, &p); err != nil || e.Operation != "group.members" {
			t.Fatalf("entry %s %s: %v", e.Operation, e.After, err)
		}
		sizes = append(sizes, len(p.Added)+len(p.Removed))
	}
	if !slices.Equal(sizes, []int{1000, 500}) {
		t.Errorf("audit entry sizes = %v, want [1000 500]", sizes)
	}
	if m := f.members(t, f.mustDirGroup(t, "big").ID); len(m) != n {
		t.Errorf("members = %d, want %d", len(m), n)
	}
}

// Sending a call again, or a late copy of an earlier one, never undoes a
// newer change.
func testDirectoryResend(t *testing.T, f *fixture) {
	u1, u2 := user("u1"), user("u2")
	var got replaced
	calls := [][]dirChange{
		{upsertUser(t, "u1", true, 1), upsertUser(t, "u2", true, 1), upsertGroup(t, "g", "Eng", 1), upsertGroup(t, "h", "Ops", 1), addMember(t, "g", u1, 1)},
		{addMember(t, "g", u2, 2), upsertSubject(t, datastore.SubjectSpec{Subject: u1, DisplayName: "One"}, true, 2), addMember(t, "h", u1, 2)},
		{removeMember(t, "g", u1, 3), deactivate(t, u2, 3), replace(t, "h", []engine.Subject{u2}, 3, &got)},
		{addMember(t, "h", u1, 4), replace(t, "h", []engine.Subject{u1, u2}, 4, &got), deleteGroup(t, "h", 4), upsertGroup(t, "g", "Engineering", 4)},
		{upsertUser(t, "u2", true, 5), addMember(t, "g", u1, 5)},
		{upsertGroup(t, "k", "Temp", 6), addMember(t, "k", u1, 6), deleteGroup(t, "k", 6)},
	}
	for i, c := range calls {
		f.sync(t, 1, c...)
		want := policyOf(t, f.s, f.tenant)
		t.Run(fmt.Sprintf("call %d at once", i+1), func(t *testing.T) {
			f.sync(t, 0, c...)
			checkSamePolicy(t, want, policyOf(t, f.s, f.tenant))
		})
	}
	want := policyOf(t, f.s, f.tenant)
	for i, c := range calls {
		t.Run(fmt.Sprintf("call %d again", i+1), func(t *testing.T) {
			f.sync(t, 0, c...)
			checkSamePolicy(t, want, policyOf(t, f.s, f.tenant))
		})
	}
}

// A change that alters nothing still raises the version, so a late copy of
// an older change is stale afterwards.
func testDirectoryVersionRaise(t *testing.T, f *fixture) {
	derek, erin := user("derek"), user("erin")
	var got replaced
	f.sync(t, 1, upsertUser(t, "derek", true, 1), upsertUser(t, "erin", true, 1), upsertGroup(t, "x1", "Eng", 1), addMember(t, "x1", derek, 1))
	f.syncOne(t, datastore.DirectoryUnchanged, upsertGroup(t, "x1", "Eng", 2))
	f.syncOne(t, datastore.DirectoryStale, removeMember(t, "x1", derek, 1))
	f.syncOne(t, datastore.DirectoryUnchanged, addMember(t, "x1", derek, 3))
	f.syncOne(t, datastore.DirectoryStale, removeMember(t, "x1", derek, 2))
	f.sync(t, 0, replace(t, "x1", []engine.Subject{derek}, 4, &got))
	f.syncOne(t, datastore.DirectoryStale, removeMember(t, "x1", derek, 3))
	f.syncOne(t, datastore.DirectoryApplied, addMember(t, "x1", erin, 5))
	f.syncOne(t, datastore.DirectoryStale, removeMember(t, "x1", erin, 4))
	f.syncOne(t, datastore.DirectoryApplied, deleteGroup(t, "x1", 6))
	f.syncOne(t, datastore.DirectoryUnchanged, deleteGroup(t, "x1", 8))
	f.syncOne(t, datastore.DirectoryStale, upsertGroup(t, "x1", "Eng", 7))
}

func testDirectoryRevisionRule(t *testing.T, f *fixture) {
	// A batch bumps once and audits each change. A no-op batch and a
	// version-only change bump and audit nothing.
	n := f.auditCount(t)
	f.sync(t, 1, upsertUser(t, "a", true, 1), upsertUser(t, "b", true, 1), upsertGroup(t, "x1", "Eng", 1), addMember(t, "x1", user("a"), 1))
	if got := f.auditCount(t) - n; got != 4 {
		t.Errorf("a batch of 4 changes left %d audit entries", got)
	}
	f.sync(t, 0, upsertUser(t, "a", true, 1), upsertGroup(t, "x1", "Eng", 1))
	f.sync(t, 0, upsertUser(t, "a", true, 7), upsertGroup(t, "x1", "Eng", 7))
	f.sync(t, 0, func(datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		return datastore.DirectoryUnchanged, nil
	})
	f.syncOne(t, datastore.DirectoryStale, upsertUser(t, "a", false, 6))

	// An error part way through leaves nothing, the version raise included.
	f.syncErr(t, datastore.ErrNotFound, upsertUser(t, "a", false, 8), addMember(t, "x1", user("nobody"), 8))
	f.syncOne(t, datastore.DirectoryApplied, upsertUser(t, "a", false, 7))

	// A method's error fails the write even when fn ignores it.
	n = f.auditCount(t)
	before := policyOf(t, f.s, f.tenant)
	_, err := f.s.WriteDirectory(t.Context(), f.tenant, actor, func(tx datastore.DirectoryTx) error {
		_, _ = tx.UpsertSubject(t.Context(), datastore.SubjectSpec{Subject: user("c")}, true, 1)
		_, _ = tx.AddMember(t.Context(), "unknown", user("c"), 1)
		return nil
	})
	if !errors.Is(err, datastore.ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
	checkUnchanged(t, f.rev, f.revision(t), n, f.auditCount(t))
	checkSamePolicy(t, before, policyOf(t, f.s, f.tenant))
}

// Each change's audit entry carries the payload the audit page reads.
func testDirectoryAudit(t *testing.T, f *fixture) {
	derek := user("derek")
	n := f.auditCount(t)
	f.sync(t, 1, upsertSubject(t, datastore.SubjectSpec{Subject: derek, DisplayName: "Derek"}, true, 1), upsertGroup(t, "x1", "Eng", 1))
	g := f.mustDirGroup(t, "x1")
	f.sync(t, 1, upsertUser(t, "derek", false, 2), upsertGroup(t, "x1", "Engineering", 2), addMember(t, "x1", derek, 2))
	f.sync(t, 1, removeMember(t, "x1", derek, 3))
	f.sync(t, 1, deleteGroup(t, "x1", 4))
	f.sync(t, 1, upsertGroup(t, "x1", "Eng", 5))

	named := `{"type":"user","id":"derek","active":true,"source":"directory","display_name":"Derek"}`
	inactive := `{"type":"user","id":"derek","active":false,"source":"directory"}`
	groupJSON := func(name string) string {
		return fmt.Sprintf(`{"id":%q,"name":%q,"source":"directory","external_id":"x1"}`, g.ID, name)
	}
	want := []struct{ op, before, after string }{
		{"subject.create", "", named},
		{"group.create", "", groupJSON("Eng")},
		{"subject.update", named, inactive},
		{"group.rename", groupJSON("Eng"), groupJSON("Engineering")},
		{"group.members", "", fmt.Sprintf(`{"group_id":%q,"added":[{"type":"user","id":"derek"}]}`, g.ID)},
		{"group.members", "", fmt.Sprintf(`{"group_id":%q,"removed":[{"type":"user","id":"derek"}]}`, g.ID)},
		{"group.delete", groupJSON("Engineering"), ""},
		{"group.restore", groupJSON("Engineering"), groupJSON("Eng")},
	}
	got := f.newAudits(t, n)
	if len(got) != len(want) {
		t.Fatalf("audited %d entries, want %d: %+v", len(got), len(want), got)
	}
	asJSON := func(s string) []byte {
		if s == "" {
			return nil
		}
		return []byte(s)
	}
	for i, w := range want {
		e := got[i]
		if e.Operation != w.op || e.Actor != actor.ID || !sameJSON(t, e.Before, asJSON(w.before)) || !sameJSON(t, e.After, asJSON(w.after)) {
			t.Errorf("entry %d = %s by %s %s -> %s, want %s by %s %s -> %s", i, e.Operation, e.Actor, e.Before, e.After, w.op, actor.ID, w.before, w.after)
		}
	}
}

// Directory sync is not held to the last-Admin guard.
func testDirectoryNoLastAdmin(t *testing.T, f *fixture) {
	boss, lead := user("boss"), user("lead")
	f.sync(t, 1, upsertUser(t, "boss", true, 1), upsertUser(t, "lead", true, 1), upsertGroup(t, "admins", "Admins", 1),
		addMember(t, "admins", lead, 1))
	f.bind(t, "admin", engine.MemberUser, boss.ID)
	f.syncOne(t, datastore.DirectoryApplied, deactivate(t, boss, 2))

	f.bind(t, "admin", engine.MemberGroup, f.mustDirGroup(t, "admins").ID)
	f.syncOne(t, datastore.DirectoryApplied, removeMember(t, "admins", lead, 2))
	hasAdmin := false
	read(t, f.s, f.tenant, func(tx datastore.TenantReadTx) error {
		for _, s := range []engine.Subject{boss, lead} {
			admin, err := tx.IsAdmin(t.Context(), s)
			if err != nil {
				return err
			}
			hasAdmin = hasAdmin || admin
		}
		return nil
	})
	if hasAdmin {
		t.Error("the tenant still has an Admin")
	}
}

func testDirectoryTenantIsolation(t *testing.T, f *fixture) {
	other := newFixture(t, f.s, f.audits)
	other.sync(t, 1, upsertUser(t, "derek", true, 5), upsertGroup(t, "x1", "Theirs", 5), addMember(t, "x1", user("derek"), 5))
	theirs := policyOf(t, f.s, other.tenant)

	f.syncErr(t, datastore.ErrNotFound, upsertUser(t, "mine", true, 1), addMember(t, "x1", user("mine"), 1))
	var got replaced
	f.syncErr(t, datastore.ErrNotFound, upsertGroup(t, "mine", "Mine", 1), replace(t, "mine", []engine.Subject{user("derek")}, 1, &got))
	f.syncOne(t, datastore.DirectoryUnchanged, removeMember(t, "x1", user("derek"), 1))
	f.syncOne(t, datastore.DirectoryUnchanged, deleteGroup(t, "x1", 1))
	f.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "x1", "Mine", 1))
	f.syncOne(t, datastore.DirectoryApplied, upsertUser(t, "derek", false, 1))

	checkSamePolicy(t, theirs, policyOf(t, f.s, other.tenant))
	if got := other.revision(t); got != other.rev {
		t.Errorf("the other tenant's revision moved from %d to %d", other.rev, got)
	}
}

func testDirectoryUnprovisioned(t *testing.T, f *fixture) {
	for _, id := range []string{newTenantID(), "acme", "not valid", ""} {
		_, err := f.s.WriteDirectory(t.Context(), id, actor, func(datastore.DirectoryTx) error { return nil })
		if !errors.Is(err, datastore.ErrTenantNotProvisioned) {
			t.Errorf("WriteDirectory(%q) = %v, want ErrTenantNotProvisioned", id, err)
		}
	}
}

// A malformed change is refused whatever the stored versions say.
func testDirectoryInvalid(t *testing.T, f *fixture) {
	f.sync(t, 1, upsertUser(t, "derek", true, 5), upsertGroup(t, "x1", "Eng", 5))
	var got replaced
	for name, c := range map[string]dirChange{
		"version 0":                         upsertUser(t, "derek", true, 0),
		"negative version":                  deactivate(t, user("derek"), -1),
		"group version 0":                   upsertGroup(t, "x1", "Eng", 0),
		"user with no id":                   upsertUser(t, "", true, 1),
		"deactivate a subject with no type": deactivate(t, engine.Subject{ID: "derek"}, 1),
		"group with no external id":         upsertGroup(t, "", "Eng", 1),
		"group with no name":                upsertGroup(t, "x1", "", 1),
		"delete with no external id":        deleteGroup(t, "", 1),
		"add with no external id":           addMember(t, "", user("derek"), 1),
		"add a subject with no id":          addMember(t, "x1", user(""), 1),
		"remove a subject with no type":     removeMember(t, "x1", engine.Subject{ID: "derek"}, 1),
		"remove at version 0":               removeMember(t, "x1", user("derek"), 0),
		"replace at version 0":              replace(t, "x1", nil, 0, &got),
		"replace with no external id":       replace(t, "", nil, 1, &got),
		"replace a subject with no id":      replace(t, "x1", []engine.Subject{user("")}, 1, &got),
	} {
		t.Run(name, func(t *testing.T) { f.syncErr(t, datastore.ErrInvalid, c) })
	}
}

// Directory sync finds groups by external id among directory groups, so it
// never reaches a manual group or Everyone.
func testDirectoryManualGroups(t *testing.T, f *fixture) {
	var manual datastore.Group
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		manual, err = tx.CreateGroup(t.Context(), "team")
		return err
	})
	before := policyOf(t, f.s, f.tenant)
	for _, id := range []string{manual.ID, manual.Name, "Everyone"} {
		f.syncOne(t, datastore.DirectoryUnchanged, deleteGroup(t, id, 1))
		f.syncErr(t, datastore.ErrNotFound, upsertUser(t, "derek", true, 1), addMember(t, id, user("derek"), 1))
	}
	checkSamePolicy(t, before, policyOf(t, f.s, f.tenant))
}

// load runs Load as a change, so a test can load before the changes that
// follow. It reports DirectoryUnchanged.
func load(t *testing.T, refs datastore.DirectoryRefs) dirChange {
	return func(tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
		return datastore.DirectoryUnchanged, tx.Load(t.Context(), refs)
	}
}

// The rules a write keeps in memory between its changes, each run with and
// without loading first. Every case is one write.
func testDirectoryWorkingSet(t *testing.T, f *fixture) {
	for _, loaded := range []bool{false, true} {
		name := "read on a miss"
		if loaded {
			name = "loaded first"
		}
		t.Run(name, func(t *testing.T) {
			w := workingSet{f: f, loaded: loaded}
			cases := w.cases()
			maps.Copy(cases, w.flushCases())
			for name, c := range cases {
				t.Run(name, c)
			}
		})
	}
}

// workingSet runs the working set cases, loading first when loaded.
type workingSet struct {
	f      *fixture
	loaded bool
}

var (
	wsDerek, wsErin, wsFay = user("derek"), user("erin"), user("fay")
	wsRefs                 = datastore.DirectoryRefs{
		Subjects: []engine.Subject{wsDerek, wsErin, wsFay},
		Groups:   []string{"x1", "x2"},
		Members: []datastore.DirectoryMember{
			{Group: "x1", Subject: wsDerek},
			{Group: "x1", Subject: wsErin},
			{Group: "x1", Subject: wsFay},
			{Group: "x2", Subject: wsDerek},
		},
	}
)

// seed is a fresh tenant with users derek and erin and group x1 holding
// derek, all at version 1.
func (w workingSet) seed(t *testing.T) *fixture {
	t.Helper()
	g := newFixture(t, w.f.s, w.f.audits)
	g.sync(t, 1, upsertUser(t, "derek", true, 1), upsertUser(t, "erin", true, 1),
		upsertGroup(t, "x1", "Eng", 1), addMember(t, "x1", wsDerek, 1))
	return g
}

// run makes changes as one write, loading first when w.loaded, and checks
// their outcomes and audit operations.
func (w workingSet) run(t *testing.T, f *fixture, outcomes []datastore.DirectoryOutcome, ops []string, changes ...dirChange) {
	t.Helper()
	if w.loaded {
		changes = append([]dirChange{load(t, wsRefs)}, changes...)
		outcomes = append([]datastore.DirectoryOutcome{datastore.DirectoryUnchanged}, outcomes...)
	}
	var bump uint64
	if len(ops) > 0 {
		bump = 1
	}
	n := f.auditCount(t)
	if got := f.sync(t, bump, changes...); !slices.Equal(got, outcomes) {
		t.Errorf("outcomes = %v, want %v", got, outcomes)
	}
	audits := f.newAudits(t, n)
	got := make([]string, 0, len(audits))
	for _, e := range audits {
		got = append(got, e.Operation)
	}
	if !slices.Equal(got, ops) {
		t.Errorf("audited %v, want %v", got, ops)
	}
}

func wantMembers(t *testing.T, f *fixture, externalID string, want ...engine.Subject) {
	t.Helper()
	if got := f.members(t, f.mustDirGroup(t, externalID).ID); !slices.Equal(got, want) {
		t.Errorf("members of %s = %v, want %v", externalID, got, want)
	}
}

func (w workingSet) cases() map[string]func(*testing.T) {
	applied, unchanged := datastore.DirectoryApplied, datastore.DirectoryUnchanged
	outcomes := func(o ...datastore.DirectoryOutcome) []datastore.DirectoryOutcome { return o }
	derek, erin, fay := wsDerek, wsErin, wsFay
	return map[string]func(*testing.T){
		"delete, restore and add": func(t *testing.T) {
			g := w.seed(t)
			w.run(t, g, outcomes(applied, applied, applied), []string{"group.delete", "group.restore", "group.members"},
				deleteGroup(t, "x1", 2), upsertGroup(t, "x1", "Eng", 3), addMember(t, "x1", erin, 3))
			wantMembers(t, g, "x1", erin)
		},
		"create and delete": func(t *testing.T) {
			g := w.seed(t)
			w.run(t, g, outcomes(applied, applied, applied), []string{"group.create", "group.members", "group.delete"},
				upsertGroup(t, "x2", "Ops", 1), addMember(t, "x2", derek, 1), deleteGroup(t, "x2", 2))
			if _, ok := g.dirGroup(t, "x2"); ok {
				t.Error("a group created and deleted in one write is live")
			}
			g.syncOne(t, datastore.DirectoryStale, upsertGroup(t, "x2", "Ops", 1))
			g.syncOne(t, datastore.DirectoryUnchanged, addMember(t, "x2", derek, 2))
			g.syncErr(t, datastore.ErrNotFound, addMember(t, "x2", derek, 3))
			g.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "x2", "Ops", 3))
			wantMembers(t, g, "x2")
		},
		"add and remove the same member": func(t *testing.T) {
			g := w.seed(t)
			w.run(t, g, outcomes(applied, applied), []string{"group.members", "group.members"},
				addMember(t, "x1", erin, 2), removeMember(t, "x1", erin, 2))
			wantMembers(t, g, "x1", derek)
			w.run(t, g, outcomes(applied, applied), []string{"group.members", "group.members"},
				removeMember(t, "x1", derek, 3), addMember(t, "x1", derek, 3))
			wantMembers(t, g, "x1", derek)
		},
		"upsert and add": func(t *testing.T) {
			g := w.seed(t)
			w.run(t, g, outcomes(applied, applied), []string{"subject.create", "group.members"},
				upsertUser(t, "fay", true, 1), addMember(t, "x1", fay, 2))
			wantMembers(t, g, "x1", derek, fay)
		},
		"a change sees the one before it": func(t *testing.T) {
			g := w.seed(t)
			n := g.auditCount(t)
			w.run(t, g, outcomes(applied, applied, applied), []string{"subject.update", "subject.update", "group.rename"},
				upsertSubject(t, datastore.SubjectSpec{Subject: erin, DisplayName: "A"}, true, 2),
				upsertSubject(t, datastore.SubjectSpec{Subject: erin, DisplayName: "B"}, true, 3),
				upsertGroup(t, "x1", "Ops", 2))
			second := g.newAudits(t, n)[1]
			if !sameJSON(t, second.Before, []byte(`{"type":"user","id":"erin","active":true,"source":"directory","display_name":"A"}`)) {
				t.Errorf("the second update's before = %s, want the first update's after", second.Before)
			}
			// The version a change left counts for the next one too.
			w.run(t, g, outcomes(applied, datastore.DirectoryStale), []string{"subject.update"},
				upsertSubject(t, datastore.SubjectSpec{Subject: erin}, true, 5),
				upsertSubject(t, datastore.SubjectSpec{Subject: erin, DisplayName: "C"}, true, 4))
		},
		"replace among other changes": func(t *testing.T) {
			g := w.seed(t)
			var got replaced
			w.run(t, g, outcomes(applied, applied, unchanged, applied, applied),
				[]string{"subject.create", "group.members", "group.members", "group.members", "group.members", "group.rename"},
				upsertUser(t, "fay", true, 1), addMember(t, "x1", erin, 2),
				replace(t, "x1", []engine.Subject{erin, fay}, 3, &got),
				removeMember(t, "x1", fay, 4), upsertGroup(t, "x1", "Ops", 4))
			if got != (replaced{added: 1, removed: 1}) {
				t.Errorf("replace = %+v, want 1 added and 1 removed", got)
			}
			wantMembers(t, g, "x1", erin)
			g.syncOne(t, datastore.DirectoryStale, addMember(t, "x1", derek, 3))
		},
	}
}

// flushCases are the working set cases where a flush part way through a
// write, or a Load after a change, must keep what the write has done.
func (w workingSet) flushCases() map[string]func(*testing.T) {
	applied, unchanged := datastore.DirectoryApplied, datastore.DirectoryUnchanged
	outcomes := func(o ...datastore.DirectoryOutcome) []datastore.DirectoryOutcome { return o }
	derek, erin, fay := wsDerek, wsErin, wsFay
	return map[string]func(*testing.T){
		"delete, restore and add back a stored member": func(t *testing.T) {
			g := w.seed(t)
			w.run(t, g, outcomes(applied, applied, applied), []string{"group.delete", "group.restore", "group.members"},
				deleteGroup(t, "x1", 2), upsertGroup(t, "x1", "Eng", 3), addMember(t, "x1", derek, 3))
			wantMembers(t, g, "x1", derek)
		},
		"remove, replace another group, add back": func(t *testing.T) {
			g := w.seed(t)
			g.sync(t, 1, upsertGroup(t, "x2", "Ops", 1))
			var got replaced
			w.run(t, g, outcomes(applied, unchanged, applied), []string{"group.members", "group.members", "group.members"},
				removeMember(t, "x1", derek, 2), replace(t, "x2", []engine.Subject{erin}, 2, &got), addMember(t, "x1", derek, 3))
			wantMembers(t, g, "x1", derek)
			wantMembers(t, g, "x2", erin)
		},
		"delete, restore and replace": func(t *testing.T) {
			g := w.seed(t)
			var got replaced
			w.run(t, g, outcomes(applied, applied, unchanged), []string{"group.delete", "group.restore", "group.members"},
				deleteGroup(t, "x1", 2), upsertGroup(t, "x1", "Eng", 3), replace(t, "x1", []engine.Subject{erin}, 3, &got))
			wantMembers(t, g, "x1", erin)
		},
		"create, replace and add again": func(t *testing.T) {
			g := w.seed(t)
			var got replaced
			w.run(t, g, outcomes(applied, unchanged, unchanged), []string{"group.create", "group.members"},
				upsertGroup(t, "x3", "New", 1), replace(t, "x3", []engine.Subject{derek}, 1, &got), addMember(t, "x3", derek, 1))
			wantMembers(t, g, "x3", derek)
		},
		"delete and restore at one version": func(t *testing.T) {
			g := w.seed(t)
			w.run(t, g, outcomes(applied, applied), []string{"group.delete", "group.restore"},
				deleteGroup(t, "x1", 2), upsertGroup(t, "x1", "Eng", 2))
			wantMembers(t, g, "x1")
			g.syncOne(t, unchanged, upsertGroup(t, "x1", "Eng", 2))
		},
		"load after a change": func(t *testing.T) {
			g := w.seed(t)
			w.run(t, g, outcomes(applied, unchanged, applied), []string{"subject.create", "group.members"},
				upsertUser(t, "fay", true, 1), load(t, wsRefs), addMember(t, "x1", fay, 2))
			wantMembers(t, g, "x1", derek, fay)
		},
	}
}

// dirState is a tenant's directory state with group ids replaced by
// external ids, so two tenants can be compared.
type dirState struct {
	Subjects []datastore.Subject
	Groups   map[string]string           // external id to name, live groups
	Members  map[string][]engine.Subject // by external id
	Audit    []string                    // operation and payloads, ids blanked
}

var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func (f *fixture) dirState(t *testing.T) dirState {
	t.Helper()
	rows := policyOf(t, f.s, f.tenant)
	s := dirState{Subjects: rows.Subjects, Groups: map[string]string{}, Members: map[string][]engine.Subject{}}
	for _, g := range rows.Groups {
		if g.Source == datastore.GroupDirectory {
			s.Groups[g.ExternalID] = g.Name
			s.Members[g.ExternalID] = f.members(t, g.ID)
		}
	}
	for _, e := range f.newAudits(t, 0) {
		s.Audit = append(s.Audit, uuidPattern.ReplaceAllString(fmt.Sprintf("%s %s %s", e.Operation, e.Before, e.After), "id"))
	}
	return s
}

// Loading first changes no result: the resend scenario and a mixed batch,
// sent to two tenants, one loading first, leave the same state and audit.
func testDirectoryLoadEquivalence(t *testing.T, f *fixture) {
	u1, u2, u3 := user("u1"), user("u2"), user("u3")
	refs := datastore.DirectoryRefs{Subjects: []engine.Subject{u1, u2, u3}, Groups: []string{"g", "h", "k"}}
	for _, g := range refs.Groups {
		for _, s := range refs.Subjects {
			refs.Members = append(refs.Members, datastore.DirectoryMember{Group: g, Subject: s})
		}
	}
	var got replaced
	calls := []struct {
		bump    uint64
		changes []dirChange
	}{
		{1, []dirChange{upsertUser(t, "u1", true, 1), upsertUser(t, "u2", true, 1), upsertGroup(t, "g", "Eng", 1), upsertGroup(t, "h", "Ops", 1), addMember(t, "g", u1, 1)}},
		{1, []dirChange{addMember(t, "g", u2, 2), upsertSubject(t, datastore.SubjectSpec{Subject: u1, DisplayName: "One"}, true, 2), addMember(t, "h", u1, 2)}},
		{1, []dirChange{removeMember(t, "g", u1, 3), deactivate(t, u2, 3), replace(t, "h", []engine.Subject{u2}, 3, &got)}},
		{1, []dirChange{addMember(t, "h", u1, 4), replace(t, "h", []engine.Subject{u1, u2}, 4, &got), deleteGroup(t, "h", 4), upsertGroup(t, "g", "Engineering", 4)}},
		{1, []dirChange{upsertUser(t, "u2", true, 5), addMember(t, "g", u1, 5)}},
		{0, []dirChange{addMember(t, "g", u2, 2), removeMember(t, "g", u1, 3), deleteGroup(t, "h", 4), upsertUser(t, "u2", true, 5)}},
		// A mixed batch: a new user and group, a restore, renames, adds and
		// removes, a delete of a group with members, and stale changes.
		{1, []dirChange{
			upsertUser(t, "u3", true, 1), upsertGroup(t, "k", "New", 1), addMember(t, "k", u3, 1), addMember(t, "k", u1, 1),
			upsertGroup(t, "h", "Ops again", 6), addMember(t, "h", u3, 6), removeMember(t, "g", u2, 6),
			deleteGroup(t, "g", 7), removeMember(t, "g", u1, 7), upsertGroup(t, "g", "Back", 8), addMember(t, "g", u2, 8),
			removeMember(t, "k", u1, 2), deactivate(t, u1, 6), upsertUser(t, "u1", true, 5), addMember(t, "h", u1, 5),
		}},
	}
	plain, loaded := newFixture(t, f.s, f.audits), newFixture(t, f.s, f.audits)
	for i, c := range calls {
		want := plain.sync(t, c.bump, c.changes...)
		if gotOutcomes := loaded.sync(t, c.bump, append([]dirChange{load(t, refs)}, c.changes...)...)[1:]; !slices.Equal(gotOutcomes, want) {
			t.Errorf("call %d: outcomes with Load %v, without %v", i+1, gotOutcomes, want)
		}
		if a, b := plain.dirState(t), loaded.dirState(t); !reflect.DeepEqual(a, b) {
			t.Fatalf("call %d: state differs\nwithout Load %+v\nwith Load    %+v", i+1, a, b)
		}
	}
}
