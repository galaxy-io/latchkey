package storetest

import (
	"errors"
	"slices"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// operatorActor is the operator an EnsureAdmin call is made as.
var operatorActor = datastore.Actor{ID: "service:ops"}

// ensureAdmin calls EnsureAdmin as the operator and checks the write as
// checkChange does: a bind is one revision bump with the audit operations
// in want, each by the operator, and no bind changes nothing at all.
func (f *fixture) ensureAdmin(t *testing.T, s engine.Subject, want ...string) {
	t.Helper()
	n := f.auditCount(t)
	before := policyOf(t, f.s, f.tenant)
	bound, rev, err := f.s.EnsureAdmin(t.Context(), f.tenant, s, operatorActor)
	if err != nil {
		t.Fatal(err)
	}
	if bound != (len(want) > 0) {
		t.Fatalf("EnsureAdmin(%v) bound = %v, want %v", s, bound, len(want) > 0)
	}
	got := f.newAudits(t, n)
	ops := make([]string, 0, len(got))
	for _, e := range got {
		ops = append(ops, e.Operation)
		if e.Actor != operatorActor.ID || e.Revision != rev {
			t.Errorf("entry %s by %s at %d, want by %s at %d", e.Operation, e.Actor, e.Revision, operatorActor.ID, rev)
		}
	}
	if !slices.Equal(ops, want) {
		t.Fatalf("audited %v, want %v", ops, want)
	}
	if !bound {
		if rev != f.rev {
			t.Fatalf("an EnsureAdmin that bound nothing moved the revision from %d to %d", f.rev, rev)
		}
		checkSamePolicy(t, before, policyOf(t, f.s, f.tenant))
		return
	}
	if rev != f.rev+1 {
		t.Fatalf("a bind moved the revision from %d to %d, want +1", f.rev, rev)
	}
	f.rev = rev
	if !f.isAdmin(t, s) {
		t.Fatalf("%v is not Admin after EnsureAdmin bound it", s)
	}
	var bindings []datastore.Binding
	read(t, f.s, f.tenant, func(tx datastore.TenantReadTx) error {
		var err error
		bindings, _, err = tx.ListBindings(t.Context(), datastore.BindingFilter{
			Role: "admin", MemberType: engine.MemberType(s.Type), MemberID: s.ID, TenantScope: true,
		}, datastore.Page{Limit: 10})
		return err
	})
	if len(bindings) != 1 || bindings[0].CreatedBy != operatorActor.ID {
		t.Errorf("Admin bindings of %v = %+v, want one created by %s", s, bindings, operatorActor.ID)
	}
}

func (f *fixture) isAdmin(t *testing.T, s engine.Subject) bool {
	t.Helper()
	var admin bool
	read(t, f.s, f.tenant, func(tx datastore.TenantReadTx) error {
		var err error
		admin, err = tx.IsAdmin(t.Context(), s)
		return err
	})
	return admin
}

// EnsureAdmin binds an Admin to a tenant that has none, and only then.
func testEnsureAdmin(t *testing.T, f *fixture) {
	carol := user("carol")
	t.Run("a tenant with no Admin gets a new manual Admin, once", func(t *testing.T) {
		f.ensureAdmin(t, carol, "subject.create", "binding.create")
		wantSubject(t, f, datastore.Subject{SubjectRecord: engine.SubjectRecord{Subject: carol, Active: true}, Source: datastore.SubjectManual})
		f.ensureAdmin(t, carol)
		f.ensureAdmin(t, user("dave"))
		if _, ok := f.subject(t, user("dave")); ok {
			t.Error("a second EnsureAdmin stored its subject")
		}
	})

	t.Run("a tenant with an Admin is left alone", func(t *testing.T) {
		g := newFixture(t, f.s, f.audits)
		boss := g.addSubject(t, "boss")
		g.bind(t, "admin", engine.MemberUser, boss.ID)
		g.ensureAdmin(t, carol)
	})

	t.Run("an existing active subject is bound and its row kept", func(t *testing.T) {
		for _, source := range []datastore.SubjectSource{datastore.SubjectJIT, datastore.SubjectManual, datastore.SubjectDirectory} {
			g := newFixture(t, f.s, f.audits)
			switch source {
			case datastore.SubjectJIT:
				if _, err := g.s.SaveJITSubject(t.Context(), g.tenant, carol); err != nil {
					t.Fatal(err)
				}
			case datastore.SubjectManual:
				g.mustWrite(t, 1, func(tx datastore.TenantTx) error {
					_, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: carol, DisplayName: "Carol", Email: "carol@example.com"})
					return err
				})
			case datastore.SubjectDirectory:
				g.syncOne(t, datastore.DirectoryApplied, upsertSubject(t, datastore.SubjectSpec{Subject: carol, DisplayName: "Carol"}, true, 3))
			}
			stored, _ := g.subject(t, carol)
			g.ensureAdmin(t, carol, "binding.create")
			if got, _ := g.subject(t, carol); got != stored {
				t.Errorf("%s: the stored row changed from %+v to %+v", source, stored, got)
			}
			if source == datastore.SubjectDirectory {
				// Its directory version is kept too.
				g.syncOne(t, datastore.DirectoryStale, upsertUser(t, "carol", false, 2))
			}
		}
	})

	t.Run("an inactive subject is refused and nothing changes", func(t *testing.T) {
		g := newFixture(t, f.s, f.audits)
		off := g.addSubject(t, "off")
		g.mustWrite(t, 1, func(tx datastore.TenantTx) error {
			_, err := tx.SetSubjectActive(t.Context(), off, false)
			return err
		})
		g.ensureAdminErr(t, off, datastore.ErrInvalid)
		// One that already holds the binding is refused the same way.
		g.bind(t, "admin", engine.MemberUser, off.ID)
		g.ensureAdminErr(t, off, datastore.ErrInvalid)
		gone := user("gone")
		g.syncOne(t, datastore.DirectoryApplied, deactivate(t, gone, 1))
		g.ensureAdminErr(t, gone, datastore.ErrInvalid)
	})

	t.Run("an Admin binding to an empty group is no Admin", func(t *testing.T) {
		g := newFixture(t, f.s, f.audits)
		g.syncOne(t, datastore.DirectoryApplied, upsertGroup(t, "empty", "Empty", 1))
		g.bind(t, "admin", engine.MemberGroup, g.mustDirGroup(t, "empty").ID)
		g.ensureAdmin(t, carol, "subject.create", "binding.create")
	})

	t.Run("an Admin binding to a deleted group is no Admin", func(t *testing.T) {
		g := newFixture(t, f.s, f.audits)
		g.sync(t, 1, upsertUser(t, "lead", true, 1), upsertGroup(t, "admins", "Admins", 1), addMember(t, "admins", user("lead"), 1))
		g.bind(t, "admin", engine.MemberGroup, g.mustDirGroup(t, "admins").ID)
		g.ensureAdmin(t, carol)
		g.syncOne(t, datastore.DirectoryApplied, deleteGroup(t, "admins", 2))
		g.ensureAdmin(t, carol, "subject.create", "binding.create")
	})

	t.Run("refusals", func(t *testing.T) {
		for _, id := range []string{newTenantID(), "", "not valid"} {
			if _, _, err := f.s.EnsureAdmin(t.Context(), id, carol, operatorActor); !errors.Is(err, datastore.ErrTenantNotProvisioned) {
				t.Errorf("EnsureAdmin(%q) = %v, want ErrTenantNotProvisioned", id, err)
			}
		}
		g := newFixture(t, f.s, f.audits)
		for _, s := range []engine.Subject{{ID: "x"}, {Type: engine.User}, {Type: "group", ID: "x"}} {
			g.ensureAdminErr(t, s, datastore.ErrInvalid)
		}
	})
}

// ensureAdminErr checks EnsureAdmin fails with want and changes nothing.
func (f *fixture) ensureAdminErr(t *testing.T, s engine.Subject, want error) {
	t.Helper()
	n := f.auditCount(t)
	before := policyOf(t, f.s, f.tenant)
	if _, _, err := f.s.EnsureAdmin(t.Context(), f.tenant, s, operatorActor); !errors.Is(err, want) {
		t.Fatalf("EnsureAdmin(%v) = %v, want %v", s, err, want)
	}
	checkUnchanged(t, f.rev, f.revision(t), n, f.auditCount(t))
	checkSamePolicy(t, before, policyOf(t, f.s, f.tenant))
}
