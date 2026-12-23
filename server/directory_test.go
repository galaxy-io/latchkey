package server_test

import (
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Directory changes, as the directory owner sends them.

func dirUpsert(v int64, s engine.Subject, active bool) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: v, Change: &latchkeyv1.DirectoryChange_UpsertSubject{
		UpsertSubject: &latchkeyv1.SubjectRecord{Subject: subject(s), Active: active},
	}}
}

func dirDeactivate(v int64, s engine.Subject) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: v, Change: &latchkeyv1.DirectoryChange_DeactivateSubject{DeactivateSubject: subject(s)}}
}

func dirGroup(v int64, externalID, name string) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: v, Change: &latchkeyv1.DirectoryChange_UpsertGroup{
		UpsertGroup: &latchkeyv1.DirectoryGroup{ExternalId: externalID, Name: name},
	}}
}

func dirDelete(v int64, externalID string) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: v, Change: &latchkeyv1.DirectoryChange_DeleteGroup{DeleteGroup: externalID}}
}

func dirAdd(v int64, externalID string, s engine.Subject) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: v, Change: &latchkeyv1.DirectoryChange_AddMember{
		AddMember: &latchkeyv1.GroupMemberChange{GroupExternalId: externalID, Subject: subject(s)},
	}}
}

func dirRemove(v int64, externalID string, s engine.Subject) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: v, Change: &latchkeyv1.DirectoryChange_RemoveMember{
		RemoveMember: &latchkeyv1.GroupMemberChange{GroupExternalId: externalID, Subject: subject(s)},
	}}
}

// applyAs sends changes to acme as the caller with token.
func (a acme) applyAs(t *testing.T, token string, changes ...*latchkeyv1.DirectoryChange) (*latchkeyv1.ApplyDirectoryChangesResponse, error) {
	t.Helper()
	resp, err := a.dir.ApplyDirectoryChanges(t.Context(), as(token, &latchkeyv1.ApplyDirectoryChangesRequest{Tenant: "acme", Changes: changes}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// sync sends changes to acme as the directory owner and fails the test on
// an error.
func (a acme) sync(t *testing.T, changes ...*latchkeyv1.DirectoryChange) *latchkeyv1.ApplyDirectoryChangesResponse {
	t.Helper()
	resp, err := a.applyAs(t, "management", changes...)
	if err != nil {
		t.Fatalf("ApplyDirectoryChanges: %v", err)
	}
	return resp
}

func (a acme) replaceAs(t *testing.T, token, externalID string, v int64, subjects ...engine.Subject) (*latchkeyv1.ReplaceDirectoryGroupMembersResponse, error) {
	t.Helper()
	req := &latchkeyv1.ReplaceDirectoryGroupMembersRequest{Tenant: "acme", GroupExternalId: externalID, SourceVersion: v}
	for _, s := range subjects {
		req.Subjects = append(req.Subjects, subject(s))
	}
	resp, err := a.dir.ReplaceDirectoryGroupMembers(t.Context(), as(token, req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// groupID finds a group of acme's by external id, through the store.
func (a acme) groupID(t *testing.T, externalID string) string {
	t.Helper()
	var id string
	if _, err := a.store.ReadTenant(t.Context(), "acme", func(tx datastore.TenantReadTx) error {
		groups, _, err := tx.ListGroups(t.Context(), "", datastore.Page{Limit: 1000})
		for _, g := range groups {
			if g.ExternalID == externalID {
				id = g.ID
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatalf("no group with external id %s", externalID)
	}
	return id
}

// storedSubject reads one of acme's subjects through the store.
func (a acme) storedSubject(t *testing.T, s engine.Subject) datastore.Subject {
	t.Helper()
	var got datastore.Subject
	if _, err := a.store.ReadTenant(t.Context(), "acme", func(tx datastore.TenantReadTx) error {
		var err error
		got, err = tx.GetSubject(t.Context(), s)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

// allowed reports whether filament's check for who on pipeline p1 allows.
func (a acme) allowed(t *testing.T, who engine.Subject, action latchkeyv1.Action) bool {
	t.Helper()
	req := a.on(who, pipeline, action, "p1")
	req.MinRevision = 0 // a directory write has already reloaded this replica
	return a.check(t, "filament", req).GetAllowed()
}

// Row 1: "Directory owner, from LATCHKEY_DIRECTORY_OWNER. Call
// DirectoryService, which accepts no other caller." Row 2: instance-level
// callers are services outside any tenant. Row 4: a caller acting as
// someone else may make read calls only.
func TestDirectoryAcceptsOnlyItsOwner(t *testing.T) {
	a := seedAcme(t)
	a.sync(t, dirGroup(1, "x1", "Eng"))
	v := int64(1)
	apply := func(token string) error {
		v++
		_, err := a.applyAs(t, token, dirGroup(v, "x1", "Eng"))
		return err
	}
	replace := func(token string) error {
		v++
		_, err := a.replaceAs(t, token, "x1", v)
		return err
	}
	for _, tc := range []struct {
		token string
		want  connect.Code
	}{
		{"management", 0},
		{"ops", connect.CodePermissionDenied},
		{"filament", connect.CodePermissionDenied},
		{"derek", connect.CodePermissionDenied},
		{"", connect.CodeUnauthenticated},
		{"mallory", connect.CodeUnauthenticated},
		{"tenant-management", connect.CodePermissionDenied},
		{"user-management", connect.CodePermissionDenied},
		{"management-as-staff", connect.CodePermissionDenied},
		{"nobody", connect.CodePermissionDenied},
	} {
		for rpc, call := range map[string]func(string) error{"ApplyDirectoryChanges": apply, "ReplaceDirectoryGroupMembers": replace} {
			t.Run(rpc+" as "+cmpToken(tc.token), func(t *testing.T) {
				if got := codeOf(call(tc.token)); got != tc.want {
					t.Errorf("code = %v, want %v", got, tc.want)
				}
			})
		}
	}
}

func cmpToken(token string) string {
	if token == "" {
		return "no token"
	}
	return token
}

// Row 3: no owner configured means the API is closed.
func TestDirectoryClosedWithoutOwner(t *testing.T) {
	closed := authority
	closed.DirectoryOwner = engine.Subject{}
	a := acme{api: startWith(t, closed)}
	if _, err := a.tenants.EnsureTenant(t.Context(), as("ops", &latchkeyv1.EnsureTenantRequest{Tenant: "acme"})); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"management", "nobody", "ops"} {
		if _, err := a.applyAs(t, token, dirGroup(1, "x1", "Eng")); codeOf(err) != connect.CodePermissionDenied {
			t.Errorf("ApplyDirectoryChanges as %s = %v, want permission_denied", token, err)
		}
		if _, err := a.replaceAs(t, token, "x1", 1); codeOf(err) != connect.CodePermissionDenied {
			t.Errorf("ReplaceDirectoryGroupMembers as %s = %v, want permission_denied", token, err)
		}
	}
}

// Row 5: "Subjects and groups written here are read only everywhere else."
func TestDirectoryRecordsAreReadOnly(t *testing.T) {
	a := seedAcme(t)
	dana, ghost := engine.Subject{Type: engine.User, ID: "dana"}, engine.Subject{Type: engine.User, ID: "ghost"}
	a.sync(t, dirUpsert(1, dana, true), dirUpsert(1, bob, true), dirDeactivate(1, ghost), dirGroup(1, "x1", "Eng"), dirAdd(1, "x1", dana))
	g := a.groupID(t, "x1")

	for name, call := range map[string]func() error{
		"SetSubjectActive on a directory user": func() error {
			_, err := a.subjects.SetSubjectActive(t.Context(), as("derek", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: subject(dana)}))
			return err
		},
		"SetSubjectActive on an adopted manual user": func() error {
			_, err := a.subjects.SetSubjectActive(t.Context(), as("derek", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: subject(bob)}))
			return err
		},
		"UpdateSubject on a directory user": func() error {
			_, err := a.subjects.UpdateSubject(t.Context(), as("derek", &latchkeyv1.UpdateSubjectRequest{Tenant: "acme", Subject: subject(dana), DisplayName: proto.String("Dana")}))
			return err
		},
		"UpdateSubject on an adopted manual user": func() error {
			_, err := a.subjects.UpdateSubject(t.Context(), as("derek", &latchkeyv1.UpdateSubjectRequest{Tenant: "acme", Subject: subject(bob), Email: proto.String("bob@example.com")}))
			return err
		},
		"UpdateGroup": func() error {
			_, err := a.groups.UpdateGroup(t.Context(), as("derek", &latchkeyv1.UpdateGroupRequest{Tenant: "acme", GroupId: g, Name: "renamed"}))
			return err
		},
		"DeleteGroup": func() error {
			_, err := a.groups.DeleteGroup(t.Context(), as("derek", &latchkeyv1.DeleteGroupRequest{Tenant: "acme", GroupId: g}))
			return err
		},
		"AddMembers": func() error {
			_, err := a.groups.AddMembers(t.Context(), as("derek", &latchkeyv1.AddMembersRequest{Tenant: "acme", GroupId: g, Subjects: []*latchkeyv1.Subject{subject(bob)}}))
			return err
		},
		"RemoveMembers": func() error {
			_, err := a.groups.RemoveMembers(t.Context(), as("derek", &latchkeyv1.RemoveMembersRequest{Tenant: "acme", GroupId: g, Subjects: []*latchkeyv1.Subject{subject(dana)}}))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := codeOf(call()); got != connect.CodeFailedPrecondition {
				t.Errorf("code = %v, want failed_precondition", got)
			}
		})
	}
	t.Run("AddSubject for a user the directory stored inactive", func(t *testing.T) {
		_, err := a.subjects.AddSubject(t.Context(), as("derek", &latchkeyv1.AddSubjectRequest{Tenant: "acme", Subject: subject(ghost)}))
		if codeOf(err) != connect.CodeAlreadyExists {
			t.Errorf("code = %v, want already_exists", codeOf(err))
		}
	})
}

// Row 6: "Directory sync is not held to the guard, since the directory is
// the source of truth."
func TestDirectoryNotHeldToTheLastAdminGuard(t *testing.T) {
	isAdmin := func(t *testing.T, a acme, s engine.Subject) bool {
		t.Helper()
		var admin bool
		if _, err := a.store.ReadTenant(t.Context(), "acme", func(tx datastore.TenantReadTx) error {
			var err error
			admin, err = tx.IsAdmin(t.Context(), s)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return admin
	}
	t.Run("deactivating the only Admin", func(t *testing.T) {
		a := seedAcme(t)
		a.sync(t, dirDeactivate(1, derek))
		if isAdmin(t, a, derek) {
			t.Error("derek is still Admin")
		}
	})
	t.Run("upsert with active unset", func(t *testing.T) {
		a := seedAcme(t)
		a.sync(t, &latchkeyv1.DirectoryChange{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_UpsertSubject{
			UpsertSubject: &latchkeyv1.SubjectRecord{Subject: subject(derek)},
		}})
		if isAdmin(t, a, derek) || a.storedSubject(t, derek).Active {
			t.Error("derek is still an active Admin")
		}
	})
	t.Run("removing the only Admin from the group that holds Admin", func(t *testing.T) {
		a := seedAcme(t)
		a.sync(t, dirGroup(1, "admins", "Admins"), dirAdd(1, "admins", derek))
		g := a.groupID(t, "admins")
		if _, err := a.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
			if _, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "admin", MemberType: engine.MemberGroup, MemberID: g}); err != nil {
				return err
			}
			bs, _, err := tx.ListBindings(t.Context(), datastore.BindingFilter{MemberType: engine.MemberUser, MemberID: derek.ID}, datastore.Page{Limit: 10})
			for _, b := range bs {
				if err == nil {
					err = tx.DeleteBinding(t.Context(), b.ID)
				}
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		a.sync(t, dirRemove(2, "admins", derek))
		if isAdmin(t, a, derek) {
			t.Error("derek is still Admin")
		}
	})
}

// Row 7: a deactivated subject is denied everything, at once.
func TestDirectoryDeactivationDeniesAtOnce(t *testing.T) {
	a := seedAcme(t)
	if !a.allowed(t, derek, read) {
		t.Fatal("derek cannot read before deactivation")
	}
	a.sync(t, dirDeactivate(1, derek))
	if a.allowed(t, derek, read) {
		t.Error("a deactivated user is still allowed")
	}
	if _, err := a.roles.ListRoles(t.Context(), as("derek", &latchkeyv1.ListRolesRequest{Tenant: "acme"})); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("a deactivated Admin's management call = %v, want permission_denied", err)
	}
	a.sync(t, dirUpsert(2, derek, true))
	if !a.allowed(t, derek, read) {
		t.Error("reactivation did not restore checks")
	}
	if _, err := a.roles.ListRoles(t.Context(), as("derek", &latchkeyv1.ListRolesRequest{Tenant: "acme"})); err != nil {
		t.Errorf("a reactivated Admin's management call = %v", err)
	}

	// eve, deactivated by an Admin, comes back through the directory.
	a.sync(t, dirUpsert(1, eve, true))
	if !a.allowed(t, eve, read) {
		t.Error("eve is still denied after the directory reactivated her")
	}
}

// Row 8: "The group grants nothing but keeps its bindings."
func TestDirectoryDeletedGroupGrantsNothing(t *testing.T) {
	a := seedAcme(t)
	dana := engine.Subject{Type: engine.User, ID: "dana"}
	a.sync(t, dirUpsert(1, dana, true), dirGroup(1, "x1", "Eng"), dirAdd(1, "x1", dana))
	g := a.groupID(t, "x1")
	b, err := a.bindings.CreateBinding(t.Context(), as("derek", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "creator", Member: memberGroup(g), Scope: resourceScope(pipeline, "p1"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !a.allowed(t, dana, update) {
		t.Fatal("the group binding does not grant")
	}

	a.sync(t, dirDelete(2, "x1"))
	if a.allowed(t, dana, update) {
		t.Error("a deleted group still grants")
	}
	listed, err := a.bindings.ListBindings(t.Context(), as("derek", &latchkeyv1.ListBindingsRequest{Tenant: "acme", Member: memberGroup(g)}))
	if err != nil || len(listed.Msg.GetBindings()) != 1 {
		t.Errorf("a deleted group's bindings = %v, %v, want its one binding", listed, err)
	}
	_, err = a.bindings.CreateBinding(t.Context(), as("derek", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "viewer", Member: memberGroup(g), Scope: tenantScope(),
	}))
	if codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a new binding to a deleted group = %v, want invalid_argument", err)
	}

	a.sync(t, dirGroup(3, "x1", "Eng"))
	if a.allowed(t, dana, update) {
		t.Error("a restored group grants before its members are sent")
	}
	if _, err := a.bindings.DeleteBinding(t.Context(), as("derek", &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: b.Msg.GetBinding().GetId()})); err != nil {
		t.Errorf("deleting the group's binding = %v", err)
	}
}

// Row 9: a user the directory deactivated cannot come back through a check.
func TestDirectoryDeactivatedUserStaysOut(t *testing.T) {
	a := seedAcme(t)
	ghost := engine.Subject{Type: engine.User, ID: "ghost"}
	a.sync(t, dirDeactivate(1, ghost))
	if _, err := a.authz.Check(t.Context(), as("ghost", &latchkeyv1.CheckRequest{
		Tenant: "acme", Subject: subject(ghost), Kind: pipeline, Action: read, ResourceId: "p1",
	})); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("ghost's own check = %v, want permission_denied", err)
	}
	resp := a.check(t, "filament", &latchkeyv1.CheckRequest{Tenant: "acme", Subject: subject(ghost), Kind: pipeline, Action: read, ResourceId: "p1"})
	if resp.GetAllowed() || resp.GetReason() != latchkeyv1.DenyReason_DENY_REASON_SUBJECT_INACTIVE {
		t.Errorf("a check on ghost = %+v, want denied as inactive", resp)
	}
	if got := a.storedSubject(t, ghost); got.Active || got.Source != datastore.SubjectDirectory {
		t.Errorf("stored ghost = %+v, want an inactive directory user", got)
	}
}

// Row 12: a service is synced as a user is. In a group it holds the group's
// role, and once deactivated it holds nothing.
func TestDirectorySyncsServices(t *testing.T) {
	a := seedAcme(t)
	ci := engine.Subject{Type: engine.Service, ID: "ci"}
	a.sync(t, dirUpsert(1, ci, true), dirGroup(1, "x1", "Eng"), dirAdd(1, "x1", ci))
	if a.allowed(t, ci, update) {
		t.Fatal("ci may update before its group holds a role")
	}
	if _, err := a.bindings.CreateBinding(t.Context(), as("derek", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "creator",
		Member: &latchkeyv1.Member{Member: &latchkeyv1.Member_GroupId{GroupId: a.groupID(t, "x1")}},
		Scope:  &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Tenant{Tenant: &emptypb.Empty{}}},
	})); err != nil {
		t.Fatal(err)
	}
	if !a.allowed(t, ci, update) {
		t.Error("ci may not update through its group's role")
	}
	a.sync(t, dirDeactivate(2, ci))
	if a.allowed(t, ci, update) {
		t.Error("ci may still update once deactivated")
	}
	if got := a.storedSubject(t, ci); got.Active || got.Source != datastore.SubjectDirectory {
		t.Errorf("stored ci = %+v, want an inactive directory service", got)
	}
}

func TestDirectoryRequestValidation(t *testing.T) {
	a := seedAcme(t)
	ok := dirGroup(1, "x1", "Eng")
	tooMany := make([]*latchkeyv1.DirectoryChange, 1001)
	for i := range tooMany {
		tooMany[i] = ok
	}
	for _, tc := range []struct {
		name    string
		changes []*latchkeyv1.DirectoryChange
		names   string // what the error must name
	}{
		{"no changes", nil, ""},
		{"more than 1,000 changes", tooMany, ""},
		{"a change with nothing set", []*latchkeyv1.DirectoryChange{ok, {SourceVersion: 1}}, "changes[1]"},
		{"source_version 0", []*latchkeyv1.DirectoryChange{ok, ok, dirGroup(0, "x1", "Eng")}, "changes[2]"},
		{"negative source_version", []*latchkeyv1.DirectoryChange{dirDelete(-1, "x1")}, "changes[0]"},
		{"subject with no id", []*latchkeyv1.DirectoryChange{dirUpsert(1, engine.Subject{Type: engine.User}, true)}, "changes[0]"},
		{"subject with no type", []*latchkeyv1.DirectoryChange{ok, {SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_DeactivateSubject{
			DeactivateSubject: &latchkeyv1.Subject{Id: "x"},
		}}}, "changes[1]"},
		{"upsert_subject with no record", []*latchkeyv1.DirectoryChange{{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_UpsertSubject{}}}, "changes[0]"},
		{"group with no external id", []*latchkeyv1.DirectoryChange{dirGroup(1, "", "Eng")}, "changes[0]"},
		{"group with no name", []*latchkeyv1.DirectoryChange{dirGroup(1, "x1", "")}, "changes[0]"},
		{"delete with no external id", []*latchkeyv1.DirectoryChange{dirDelete(1, "")}, "changes[0]"},
		{"member with no group", []*latchkeyv1.DirectoryChange{dirAdd(1, "", derek)}, "changes[0]"},
		{"member with no subject", []*latchkeyv1.DirectoryChange{{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_RemoveMember{
			RemoveMember: &latchkeyv1.GroupMemberChange{GroupExternalId: "x1"},
		}}}, "changes[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := a.applyAs(t, "management", tc.changes...)
			if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(fmt.Sprint(err), tc.names) {
				t.Errorf("error = %v, want invalid_argument naming %q", err, tc.names)
			}
		})
	}

	tooManySubjects := make([]engine.Subject, 10001)
	for i := range tooManySubjects {
		tooManySubjects[i] = derek
	}
	for _, tc := range []struct {
		name       string
		externalID string
		version    int64
		subjects   []engine.Subject
		names      string
	}{
		{"more than 10,000 subjects", "x1", 1, tooManySubjects, ""},
		{"source_version 0", "x1", 0, nil, ""},
		{"no external id", "", 1, nil, ""},
		{"a subject with no id", "x1", 1, []engine.Subject{derek, {Type: engine.User}}, "subjects[1]"},
	} {
		t.Run("replace with "+tc.name, func(t *testing.T) {
			_, err := a.replaceAs(t, "management", tc.externalID, tc.version, tc.subjects...)
			if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(fmt.Sprint(err), tc.names) {
				t.Errorf("error = %v, want invalid_argument naming %q", err, tc.names)
			}
		})
	}
	if rev := a.revision(t); rev != a.rev {
		t.Errorf("refused requests moved the revision from %d to %d", a.rev, rev)
	}
}

// revision reads acme's access revision from the store.
func (a acme) revision(t *testing.T) uint64 {
	t.Helper()
	revs, err := a.store.Revisions(t.Context(), []string{"acme"})
	if err != nil {
		t.Fatal(err)
	}
	return revs.Tenants["acme"]
}

// Each count limit holds at the limit and refuses one over it.
func TestDirectoryLimits(t *testing.T) {
	a := seedAcme(t)
	users := make([]engine.Subject, 10000)
	for i := range users {
		users[i] = engine.Subject{Type: engine.User, ID: fmt.Sprintf("u%05d", i)}
	}
	for batch := range 10 {
		changes := make([]*latchkeyv1.DirectoryChange, 1000)
		for i := range changes {
			changes[i] = dirUpsert(1, users[batch*1000+i], true)
		}
		if resp := a.sync(t, changes...); resp.GetApplied() != 1000 {
			t.Fatalf("batch %d applied %d of 1,000", batch, resp.GetApplied())
		}
	}
	over := make([]*latchkeyv1.DirectoryChange, 1001)
	for i := range over {
		over[i] = dirUpsert(2, users[i], true)
	}
	if _, err := a.applyAs(t, "management", over...); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("1,001 changes = %v, want invalid_argument", err)
	}

	a.sync(t, dirGroup(1, "all", "All"))
	resp, err := a.replaceAs(t, "management", "all", 2, users...)
	if err != nil || resp.GetAdded() != 10000 {
		t.Fatalf("replace with 10,000 subjects = %v, %v", resp, err)
	}
	if _, err := a.replaceAs(t, "management", "all", 3, append(users, derek)...); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("replace with 10,001 subjects = %v, want invalid_argument", err)
	}
}

// applied, skipped and stale add up to the number of changes sent.
func TestDirectoryCounts(t *testing.T) {
	a := seedAcme(t)
	dana := engine.Subject{Type: engine.User, ID: "dana"}
	resp := a.sync(t, dirUpsert(2, dana, true), dirUpsert(2, dana, true), dirUpsert(1, dana, false), dirGroup(1, "x1", "Eng"), dirRemove(1, "x1", dana))
	if resp.GetApplied() != 2 || resp.GetSkipped() != 2 || resp.GetStale() != 1 {
		t.Errorf("counts = applied %d, skipped %d, stale %d, want 2, 2, 1", resp.GetApplied(), resp.GetSkipped(), resp.GetStale())
	}
	if resp.GetRevision() != a.rev+1 {
		t.Errorf("revision = %d, want %d", resp.GetRevision(), a.rev+1)
	}

	// A repeat changes nothing and returns the same revision.
	again := a.sync(t, dirUpsert(2, dana, true))
	if again.GetSkipped() != 1 || again.GetRevision() != resp.GetRevision() {
		t.Errorf("a repeat = %+v, want skipped at revision %d", again, resp.GetRevision())
	}

	rep, err := a.replaceAs(t, "management", "x1", 2, dana)
	if err != nil || rep.GetAdded() != 1 || rep.GetRemoved() != 0 || rep.GetStale() || rep.GetRevision() != resp.GetRevision()+1 {
		t.Errorf("replace = %+v, %v", rep, err)
	}
	stale, err := a.replaceAs(t, "management", "x1", 1)
	if err != nil || !stale.GetStale() || stale.GetRemoved() != 0 || stale.GetRevision() != rep.GetRevision() {
		t.Errorf("an older replace = %+v, %v, want stale at revision %d", stale, err, rep.GetRevision())
	}
}

func TestDirectoryErrors(t *testing.T) {
	a := seedAcme(t)
	_, err := a.dir.ApplyDirectoryChanges(t.Context(), as("management", &latchkeyv1.ApplyDirectoryChangesRequest{
		Tenant: "globex", Changes: []*latchkeyv1.DirectoryChange{dirGroup(1, "x1", "Eng")},
	}))
	if codeOf(err) != connect.CodeNotFound {
		t.Errorf("an unprovisioned tenant = %v, want not_found", err)
	}
	_, err = a.applyAs(t, "management", dirGroup(1, "x1", "Eng"), dirAdd(1, "x1", engine.Subject{Type: engine.User, ID: "nobody"}))
	if codeOf(err) != connect.CodeNotFound || !strings.Contains(err.Error(), "changes[1]") {
		t.Errorf("adding an unknown subject = %v, want not_found naming changes[1]", err)
	}
	_, err = a.applyAs(t, "management", dirAdd(1, "unknown", derek))
	if codeOf(err) != connect.CodeNotFound || !strings.Contains(err.Error(), "changes[0]") {
		t.Errorf("adding to an unknown group = %v, want not_found naming changes[0]", err)
	}
	if _, err := a.replaceAs(t, "management", "unknown", 1, derek); codeOf(err) != connect.CodeNotFound {
		t.Errorf("replacing an unknown group = %v, want not_found", err)
	}
	if rev := a.revision(t); rev != a.rev {
		t.Errorf("failed writes moved the revision from %d to %d", a.rev, rev)
	}
}

// A tenant provisioned after the server started, and not yet in its
// snapshot, is synced and checked at once.
func TestDirectoryTenantNotYetLoaded(t *testing.T) {
	a := seedAcme(t)
	if _, _, err := a.store.EnsureTenant(t.Context(), "initech", nil, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	resp, err := a.dir.ApplyDirectoryChanges(t.Context(), as("management", &latchkeyv1.ApplyDirectoryChangesRequest{
		Tenant: "initech", Changes: []*latchkeyv1.DirectoryChange{dirDeactivate(1, ivan)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	check := a.check(t, "filament", &latchkeyv1.CheckRequest{Tenant: "initech", Subject: subject(ivan), Kind: pipeline, Action: read, ResourceId: "p1"})
	if check.GetAllowed() || check.GetRevision() != resp.Msg.GetRevision() {
		t.Errorf("check = %+v, want denied at revision %d", check, resp.Msg.GetRevision())
	}
}

// Directory writes are audited as the fixed actor directory, not the
// service that called.
func TestDirectoryAuditActor(t *testing.T) {
	a := seedAcme(t)
	a.sync(t, dirGroup(1, "x1", "Eng"), dirUpsert(1, engine.Subject{Type: engine.User, ID: "dana"}, true))
	resp, err := a.audit.ListAuditEntries(t.Context(), as("derek", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Actor: "directory"}))
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, e := range resp.Msg.GetEntries() {
		ops = append(ops, e.GetOperation())
	}
	if len(ops) != 2 || !strings.Contains(strings.Join(ops, ","), "group.create") || !strings.Contains(strings.Join(ops, ","), "subject.create") {
		t.Errorf("entries by directory = %v", ops)
	}
	byService, err := a.audit.ListAuditEntries(t.Context(), as("derek", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Actor: mgmt.String()}))
	if err != nil || len(byService.Msg.GetEntries()) != 0 {
		t.Errorf("entries by %s = %v, %v, want none", mgmt, byService, err)
	}
}

// A request at the change limit is applied as one write and counted per
// change.
func TestDirectoryFullBatchCounts(t *testing.T) {
	a := seedAcme(t)
	u := func(i int) engine.Subject { return engine.Subject{Type: engine.User, ID: fmt.Sprintf("u%03d", i)} }
	g := func(i int) string { return fmt.Sprintf("g%02d", i%100) }
	var changes []*latchkeyv1.DirectoryChange
	for i := range 300 {
		changes = append(changes, dirUpsert(2, u(i), true))
	}
	for i := range 100 {
		changes = append(changes, dirGroup(1, g(i), "Group"))
	}
	for i := range 300 {
		changes = append(changes, dirAdd(2, g(i), u(i)))
	}
	for i := range 100 {
		changes = append(changes, dirAdd(2, g(i), u(i)), dirUpsert(1, u(i), false), dirRemove(2, g(i+1), u(i)))
	}
	resp := a.sync(t, changes...)
	if resp.GetApplied() != 700 || resp.GetSkipped() != 200 || resp.GetStale() != 100 || resp.GetRevision() != a.rev+1 {
		t.Errorf("1,000 changes = applied %d, skipped %d, stale %d at revision %d, want 700, 200, 100 at %d",
			resp.GetApplied(), resp.GetSkipped(), resp.GetStale(), resp.GetRevision(), a.rev+1)
	}
	if !a.storedSubject(t, u(0)).Active {
		t.Error("a stale change deactivated u000")
	}
}
