package server_test

import (
	"testing"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// ensureAs calls EnsureTenant for tenant as the caller with token, naming
// admin as first_admin when it is not zero.
func (a acme) ensureAs(t *testing.T, token, tenant string, admin engine.Subject) (*latchkeyv1.EnsureTenantResponse, error) {
	t.Helper()
	req := &latchkeyv1.EnsureTenantRequest{Tenant: tenant}
	if admin != (engine.Subject{}) {
		req.FirstAdmin = subject(admin)
	}
	resp, err := a.tenants.EnsureTenant(t.Context(), as(token, req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// tenantState is what a call that binds nothing must leave alone: the
// tenant's revision, its audit log and whether it has an Admin.
type tenantState struct {
	revision uint64
	audits   int
	hasAdmin bool
}

func (a acme) stateOf(t *testing.T, tenant string) tenantState {
	t.Helper()
	var st tenantState
	rev, err := a.store.ReadTenant(t.Context(), tenant, func(tx datastore.TenantReadTx) error {
		_, n, err := tx.ListAudit(t.Context(), datastore.AuditFilter{}, datastore.Page{Limit: 1})
		st.audits = n
		if err != nil {
			return err
		}
		subjects, _, err := tx.ListSubjects(t.Context(), "", datastore.Page{Limit: 1000})
		for _, s := range subjects {
			admin, aerr := tx.IsAdmin(t.Context(), s.Subject)
			if aerr != nil {
				return aerr
			}
			st.hasAdmin = st.hasAdmin || admin
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	st.revision = rev
	return st
}

// manages reports whether the caller with token may make a management call
// in its tenant, which only an Admin may.
func (a acme) manages(t *testing.T, token, tenant string) bool {
	t.Helper()
	_, err := a.groups.CreateGroup(t.Context(), as(token, &latchkeyv1.CreateGroupRequest{Tenant: tenant, Name: "made by " + token}))
	if err != nil && codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("CreateGroup as %s: %v", token, err)
	}
	return err == nil
}

// unchanged checks a call bound nothing and left tenant as it was.
func (a acme) unchanged(t *testing.T, resp *latchkeyv1.EnsureTenantResponse, err error, tenant string, before tenantState) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetAdminBound() || resp.GetCreated() || resp.GetRevision() != before.revision {
		t.Errorf("response = %+v, want nothing bound at revision %d", resp, before.revision)
	}
	if after := a.stateOf(t, tenant); after != before {
		t.Errorf("tenant changed from %+v to %+v", before, after)
	}
}

// Sentence 1: an operator's EnsureTenant on a tenant whose only Admin the
// directory deactivated binds first_admin, and that subject can manage the
// tenant at once.
func TestOperatorRestoresAnAdminTheDirectoryRemoved(t *testing.T) {
	a := seedAcme(t)
	a.sync(t, dirDeactivate(1, derek))
	before := a.stateOf(t, "acme")
	if before.hasAdmin || a.manages(t, "alice", "acme") {
		t.Fatal("the seed left acme with an Admin")
	}
	resp, err := a.ensureAs(t, "ops", "acme", alice)
	if err != nil {
		t.Fatal(err)
	}
	if !resp.GetAdminBound() || resp.GetCreated() || resp.GetRevision() != before.revision+1 {
		t.Errorf("response = %+v, want admin_bound at revision %d", resp, before.revision+1)
	}
	if !a.manages(t, "alice", "acme") {
		t.Error("the new Admin's management call was refused")
	}
	entries, err := a.audit.ListAuditEntries(t.Context(), as("alice", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Actor: ops.String()}))
	if err != nil {
		t.Fatal(err)
	}
	var opsAudited []string
	for _, e := range entries.Msg.GetEntries() {
		opsAudited = append(opsAudited, e.GetOperation())
	}
	if len(opsAudited) != 2 {
		t.Errorf("entries by the operator = %v, want subject.create and binding.create", opsAudited)
	}
}

// Sentence 2: a domain owner's EnsureTenant never binds, whatever the
// tenant's state.
func TestOwnerNeverRestoresAnAdmin(t *testing.T) {
	a := seedAcme(t)
	a.sync(t, dirDeactivate(1, derek))
	before := a.stateOf(t, "acme")
	resp, err := a.ensureAs(t, "filament", "acme", alice)
	a.unchanged(t, resp, err, "acme", before)
	if a.manages(t, "alice", "acme") {
		t.Error("alice manages acme after a domain owner's call")
	}
}

// Sentence 3: a tenant that has an Admin is left exactly as it is.
func TestOperatorLeavesATenantWithAnAdmin(t *testing.T) {
	a := seedAcme(t)
	before := a.stateOf(t, "acme")
	resp, err := a.ensureAs(t, "ops", "acme", alice)
	a.unchanged(t, resp, err, "acme", before)
}

// Sentence 4: a tenant provisioned with no first Admin can be given one by
// an operator.
func TestOperatorGivesAnAdminToATenantMadeWithout(t *testing.T) {
	a := seedAcme(t)
	if resp, err := a.ensureAs(t, "ops", "initech", engine.Subject{}); err != nil || !resp.GetCreated() || resp.GetAdminBound() {
		t.Fatalf("provisioning with no first Admin = %+v, %v", resp, err)
	}
	if a.manages(t, "ivan", "initech") {
		t.Fatal("ivan manages initech before being bound")
	}
	if resp, err := a.ensureAs(t, "ops", "initech", ivan); err != nil || !resp.GetAdminBound() {
		t.Fatalf("EnsureTenant = %+v, %v, want admin_bound", resp, err)
	}
	if !a.manages(t, "ivan", "initech") {
		t.Error("ivan cannot manage initech after being bound")
	}
}

// Sentence 5: a first_admin that exists and is inactive is refused and
// nothing changes. One that exists and is active, from just-in-time, manual
// or the directory, is bound and its stored row is unchanged.
func TestOperatorRestoreAndExistingSubjects(t *testing.T) {
	t.Run("inactive", func(t *testing.T) {
		a := seedAcme(t)
		a.sync(t, dirDeactivate(1, derek))
		before := a.stateOf(t, "acme")
		for _, s := range []engine.Subject{eve, derek} {
			if _, err := a.ensureAs(t, "ops", "acme", s); codeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("binding inactive %v = %v, want invalid_argument", s, err)
			}
		}
		if after := a.stateOf(t, "acme"); after != before {
			t.Errorf("a refused call changed acme from %+v to %+v", before, after)
		}
	})
	dana := engine.Subject{Type: engine.User, ID: "dana"}
	for name, setup := range map[string]func(t *testing.T, a acme) engine.Subject{
		"just in time": func(t *testing.T, a acme) engine.Subject {
			if _, err := a.store.SaveJITSubject(t.Context(), "acme", dana); err != nil {
				t.Fatal(err)
			}
			return dana
		},
		"manual": func(*testing.T, acme) engine.Subject { return bob },
		"directory": func(t *testing.T, a acme) engine.Subject {
			a.sync(t, &latchkeyv1.DirectoryChange{SourceVersion: 4, Change: &latchkeyv1.DirectoryChange_UpsertSubject{
				UpsertSubject: &latchkeyv1.SubjectRecord{Subject: subject(dana), Active: true, DisplayName: "Dana"},
			}})
			return dana
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := seedAcme(t)
			s := setup(t, a)
			a.sync(t, dirDeactivate(1, derek))
			stored := a.storedSubject(t, s)
			if resp, err := a.ensureAs(t, "ops", "acme", s); err != nil || !resp.GetAdminBound() {
				t.Fatalf("EnsureTenant = %+v, %v, want admin_bound", resp, err)
			}
			if got := a.storedSubject(t, s); got != stored {
				t.Errorf("the stored row changed from %+v to %+v", stored, got)
			}
		})
	}
}

// Sentence 6: an Admin binding to a directory group that is empty or deleted
// is no Admin, so the bind happens.
func TestOperatorRestoreThroughGroups(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		a := seedAcme(t)
		changes := []*latchkeyv1.DirectoryChange{dirGroup(1, "admins", "Admins")}
		if deleted {
			changes = append(changes, dirUpsert(1, alice, true), dirAdd(1, "admins", alice))
		}
		a.sync(t, changes...)
		g := a.groupID(t, "admins")
		if _, err := a.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
			_, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "admin", MemberType: engine.MemberGroup, MemberID: g})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		a.sync(t, dirDeactivate(1, derek))
		if deleted {
			if !a.stateOf(t, "acme").hasAdmin {
				t.Fatal("the group does not hold Admin before its delete")
			}
			a.sync(t, dirDelete(2, "admins"))
		}
		if resp, err := a.ensureAs(t, "ops", "acme", bob); err != nil || !resp.GetAdminBound() {
			t.Errorf("deleted %v: EnsureTenant = %+v, %v, want admin_bound", deleted, resp, err)
		}
	}
}

// Sentence 7: an operator acting as someone else is refused, and an
// operator's call for a tenant that does not exist just creates it.
func TestOperatorRestoreRefusalsAndCreation(t *testing.T) {
	a := seedAcme(t)
	a.sync(t, dirDeactivate(1, derek))
	before := a.stateOf(t, "acme")
	if _, err := a.ensureAs(t, "ops-as-staff", "acme", alice); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("staff acting as the operator = %v, want permission_denied", err)
	}
	if after := a.stateOf(t, "acme"); after != before {
		t.Errorf("a refused call changed acme from %+v to %+v", before, after)
	}
	resp, err := a.ensureAs(t, "ops", "globex", alice)
	if err != nil || !resp.GetCreated() || !resp.GetAdminBound() {
		t.Errorf("a new tenant = %+v, %v, want created with its Admin bound", resp, err)
	}
}
