package server_test

import (
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// management is acme as the authorization tests seed it, plus an Admin
// binding for eve, who is deactivated, and a custom role to update.
type management struct {
	acme
	n atomic.Int64 // makes each call's names unique
}

func seedManagement(t *testing.T) *management {
	t.Helper()
	m := &management{acme: seedAcme(t)}
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		if _, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "admin", MemberType: engine.MemberUser, MemberID: eve.ID}); err != nil {
			return err
		}
		_, err := tx.CreateRole(t.Context(), datastore.RoleSpec{Name: "editor", Permissions: []engine.Permission{{KindPattern: pipeline, Action: engine.Update}}})
		return err
	})
	return m
}

// storeWrite writes to acme straight through the store, as another
// replica's write would arrive: this replica's snapshot does not hear of it.
func (m *management) storeWrite(t *testing.T, fn func(datastore.TenantTx) error) {
	t.Helper()
	if _, err := m.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, fn); err != nil {
		t.Fatal(err)
	}
}

func (m *management) name(prefix string) string { return fmt.Sprintf("%s-%d", prefix, m.n.Add(1)) }

// group makes a manual group through the store and returns its id.
func (m *management) group(t *testing.T, members ...engine.Subject) string {
	t.Helper()
	var id string
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		g, err := tx.CreateGroup(t.Context(), m.name("group"))
		id = g.ID
		if err != nil || len(members) == 0 {
			return err
		}
		return tx.AddMembers(t.Context(), g.ID, members)
	})
	return id
}

func tenantScope() *latchkeyv1.Scope {
	return &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Tenant{Tenant: &emptypb.Empty{}}}
}

func resourceScope(kind, id string) *latchkeyv1.Scope {
	return &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: kind, Id: id}}}
}

func memberSubject(s engine.Subject) *latchkeyv1.Member {
	return &latchkeyv1.Member{Member: &latchkeyv1.Member_Subject{Subject: subject(s)}}
}

func memberGroup(id string) *latchkeyv1.Member {
	return &latchkeyv1.Member{Member: &latchkeyv1.Member_GroupId{GroupId: id}}
}

// managementCall is one management RPC, made in acme with whatever it needs
// set up first.
type managementCall struct {
	write bool
	call  func(t *testing.T, m *management, token string) error
}

func managementCalls() map[string]managementCall {
	return map[string]managementCall{
		"ListRoles": {false, func(t *testing.T, m *management, token string) error {
			_, err := m.roles.ListRoles(t.Context(), as(token, &latchkeyv1.ListRolesRequest{Tenant: "acme"}))
			return err
		}},
		"GetRole": {false, func(t *testing.T, m *management, token string) error {
			_, err := m.roles.GetRole(t.Context(), as(token, &latchkeyv1.GetRoleRequest{Tenant: "acme", Role: "admin"}))
			return err
		}},
		"CreateRole": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.roles.CreateRole(t.Context(), as(token, &latchkeyv1.CreateRoleRequest{
				Tenant: "acme", Name: m.name("role"), Permissions: []*latchkeyv1.Permission{{KindPattern: pipeline, Action: update}},
			}))
			return err
		}},
		"UpdateRole": {true, func(t *testing.T, m *management, token string) error {
			var etag string
			m.storeWrite(t, func(tx datastore.TenantTx) error {
				role, err := tx.GetRole(t.Context(), "editor")
				etag = role.ETag()
				return err
			})
			_, err := m.roles.UpdateRole(t.Context(), as(token, &latchkeyv1.UpdateRoleRequest{
				Tenant: "acme", Role: "editor", Description: m.name("described"), Permissions: []*latchkeyv1.Permission{{KindPattern: pipeline, Action: update}},
				Etag: etag,
			}))
			return err
		}},
		"DeleteRole": {true, func(t *testing.T, m *management, token string) error {
			name := m.name("doomed")
			m.storeWrite(t, func(tx datastore.TenantTx) error {
				_, err := tx.CreateRole(t.Context(), datastore.RoleSpec{Name: name})
				return err
			})
			_, err := m.roles.DeleteRole(t.Context(), as(token, &latchkeyv1.DeleteRoleRequest{Tenant: "acme", Role: name}))
			return err
		}},
		"ListBindings": {false, func(t *testing.T, m *management, token string) error {
			_, err := m.bindings.ListBindings(t.Context(), as(token, &latchkeyv1.ListBindingsRequest{Tenant: "acme"}))
			return err
		}},
		"CreateBinding": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.bindings.CreateBinding(t.Context(), as(token, &latchkeyv1.CreateBindingRequest{
				Tenant: "acme", Role: "creator", Member: memberSubject(bob), Scope: resourceScope(pipeline, m.name("p")),
			}))
			return err
		}},
		"DeleteBinding": {true, func(t *testing.T, m *management, token string) error {
			var id string
			m.storeWrite(t, func(tx datastore.TenantTx) error {
				b, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{
					Role: "creator", MemberType: engine.MemberUser, MemberID: bob.ID, Kind: pipeline, ResourceID: m.name("p"),
				})
				id = b.ID
				return err
			})
			_, err := m.bindings.DeleteBinding(t.Context(), as(token, &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: id}))
			return err
		}},
		"ListGroups": {false, func(t *testing.T, m *management, token string) error {
			_, err := m.groups.ListGroups(t.Context(), as(token, &latchkeyv1.ListGroupsRequest{Tenant: "acme"}))
			return err
		}},
		"ListMembers": {false, func(t *testing.T, m *management, token string) error {
			_, err := m.groups.ListMembers(t.Context(), as(token, &latchkeyv1.ListMembersRequest{Tenant: "acme", GroupId: m.everyoneID}))
			return err
		}},
		"CreateGroup": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.groups.CreateGroup(t.Context(), as(token, &latchkeyv1.CreateGroupRequest{Tenant: "acme", Name: m.name("team")}))
			return err
		}},
		"UpdateGroup": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.groups.UpdateGroup(t.Context(), as(token, &latchkeyv1.UpdateGroupRequest{Tenant: "acme", GroupId: m.group(t), Name: m.name("renamed")}))
			return err
		}},
		"DeleteGroup": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.groups.DeleteGroup(t.Context(), as(token, &latchkeyv1.DeleteGroupRequest{Tenant: "acme", GroupId: m.group(t)}))
			return err
		}},
		"AddMembers": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.groups.AddMembers(t.Context(), as(token, &latchkeyv1.AddMembersRequest{
				Tenant: "acme", GroupId: m.group(t), Subjects: []*latchkeyv1.Subject{subject(bob)},
			}))
			return err
		}},
		"RemoveMembers": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.groups.RemoveMembers(t.Context(), as(token, &latchkeyv1.RemoveMembersRequest{
				Tenant: "acme", GroupId: m.group(t, bob), Subjects: []*latchkeyv1.Subject{subject(bob)},
			}))
			return err
		}},
		"ListSubjects": {false, func(t *testing.T, m *management, token string) error {
			_, err := m.subjects.ListSubjects(t.Context(), as(token, &latchkeyv1.ListSubjectsRequest{Tenant: "acme"}))
			return err
		}},
		"GetSubject": {false, func(t *testing.T, m *management, token string) error {
			_, err := m.subjects.GetSubject(t.Context(), as(token, &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: subject(bob)}))
			return err
		}},
		"AddSubject": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.subjects.AddSubject(t.Context(), as(token, &latchkeyv1.AddSubjectRequest{
				Tenant: "acme", Subject: subject(engine.Subject{Type: engine.User, ID: m.name("u")}),
			}))
			return err
		}},
		"SetSubjectActive": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.subjects.SetSubjectActive(t.Context(), as(token, &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: subject(bob), Active: true}))
			return err
		}},
		"UpdateSubject": {true, func(t *testing.T, m *management, token string) error {
			_, err := m.subjects.UpdateSubject(t.Context(), as(token, &latchkeyv1.UpdateSubjectRequest{Tenant: "acme", Subject: subject(bob), DisplayName: proto.String(m.name("Bob"))}))
			return err
		}},
	}
}

// UpdateSubject replaces only the fields a request sets, and an empty one
// clears the stored value.
func TestUpdateSubjectKeepsUnsetFields(t *testing.T) {
	m := seedManagement(t)
	nina := engine.Subject{Type: engine.User, ID: "nina"}
	if _, err := m.subjects.AddSubject(t.Context(), as("derek", &latchkeyv1.AddSubjectRequest{
		Tenant: "acme", Subject: subject(nina), DisplayName: "Nina", Email: "nina@example.com",
	})); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name, email *string
		wantName    string
		wantEmail   string
	}{
		{email: proto.String("nina@acme.test"), wantName: "Nina", wantEmail: "nina@acme.test"},
		{name: proto.String(""), wantEmail: "nina@acme.test"},
		{name: proto.String("Nina Park"), email: proto.String(""), wantName: "Nina Park"},
	} {
		resp, err := m.subjects.UpdateSubject(t.Context(), as("derek", &latchkeyv1.UpdateSubjectRequest{
			Tenant: "acme", Subject: subject(nina), DisplayName: step.name, Email: step.email,
		}))
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Msg.GetSubject(); got.GetDisplayName() != step.wantName || got.GetEmail() != step.wantEmail {
			t.Errorf("after setting name %v, email %v: got %q <%s>, want %q <%s>",
				step.name, step.email, got.GetDisplayName(), got.GetEmail(), step.wantName, step.wantEmail)
		}
	}
	_, err := m.subjects.UpdateSubject(t.Context(), as("derek", &latchkeyv1.UpdateSubjectRequest{
		Tenant: "acme", Subject: subject(engine.Subject{Type: engine.User, ID: "nobody"}), DisplayName: proto.String("Nobody"),
	}))
	if codeOf(err) != connect.CodeNotFound {
		t.Errorf("updating an unknown subject: %v, want not_found", err)
	}
	_, err = m.subjects.UpdateSubject(t.Context(), as("derek", &latchkeyv1.UpdateSubjectRequest{Tenant: "acme", Subject: subject(nina)}))
	if codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an update setting nothing: %v, want invalid_argument", err)
	}
}

// TestManagementRules is security.mdx's "Tenant Admin: manage roles,
// bindings, manual groups and subjects in the tenant", and its rule that a
// caller acting inside a tenant must be a known, active subject of it: every
// management RPC, for every kind of caller.
func TestManagementRules(t *testing.T) {
	m := seedManagement(t)
	callers := []struct {
		token string
		why   string
		read  connect.Code
		write connect.Code
	}{
		{"derek", "acme's Admin", 0, 0},
		{"bob", "an active user who is not an Admin", connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"eve", "a deactivated Admin whose token still works", connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"alice", "a user acme has never seen", connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"ivan", "another tenant's user", connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"filament", "a domain owner", connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"ops", "an operator", connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"tenant-ops", "an operator's id from inside acme", connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"derek-as-staff", "staff acting as acme's Admin", 0, connect.CodePermissionDenied},
		{"", "no token", connect.CodeUnauthenticated, connect.CodeUnauthenticated},
	}
	calls := managementCalls()
	for _, rpc := range slices.Sorted(func(yield func(string) bool) {
		for name := range calls {
			if !yield(name) {
				return
			}
		}
	}) {
		c := calls[rpc]
		for _, caller := range callers {
			want := caller.read
			if c.write {
				want = caller.write
			}
			t.Run(rpc+"/"+caller.why, func(t *testing.T) {
				if got := codeOf(c.call(t, m, caller.token)); got != want {
					t.Errorf("code = %v, want %v", got, want)
				}
			})
		}
	}
}

// A request naming another tenant than the caller's is refused, whoever the
// caller is in its own tenant.
func TestManagementStaysInTheCallersTenant(t *testing.T) {
	m := seedManagement(t)
	if _, err := m.tenants.EnsureTenant(t.Context(), as("filament", &latchkeyv1.EnsureTenantRequest{
		Tenant: "initech", FirstAdmin: subject(ivan),
	})); err != nil {
		t.Fatal(err)
	}
	for token, tenant := range map[string]string{"derek": "initech", "ivan": "acme"} {
		_, err := m.roles.ListRoles(t.Context(), as(token, &latchkeyv1.ListRolesRequest{Tenant: tenant}))
		if codeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s listing %s's roles: %v, want PermissionDenied", token, tenant, err)
		}
	}
	if _, err := m.roles.ListRoles(t.Context(), as("ivan", &latchkeyv1.ListRolesRequest{Tenant: "initech"})); err != nil {
		t.Errorf("ivan in his own tenant: %v", err)
	}
	// An instance-level caller naming no tenant matches no tenant.
	if _, err := m.roles.ListRoles(t.Context(), as("ops", &latchkeyv1.ListRolesRequest{})); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("an operator naming no tenant: %v, want PermissionDenied", err)
	}
	// The rule, not only the Admin check, refuses this: ivan is initech's
	// Admin, but his token is from inside acme.
	if _, err := m.roles.ListRoles(t.Context(), as("ivan-in-acme", &latchkeyv1.ListRolesRequest{Tenant: "initech"})); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("initech's Admin calling from inside acme: %v, want PermissionDenied", err)
	}
}

// A caller from a tenant that is not provisioned yet gets NotFound, for a
// read and a write alike, and nothing is created.
func TestManagementTenantNotProvisioned(t *testing.T) {
	m := seedManagement(t)
	if _, err := m.roles.ListRoles(t.Context(), as("ivan", &latchkeyv1.ListRolesRequest{Tenant: "initech"})); codeOf(err) != connect.CodeNotFound {
		t.Errorf("listing initech's roles: %v, want NotFound", err)
	}
	if _, err := m.groups.CreateGroup(t.Context(), as("ivan", &latchkeyv1.CreateGroupRequest{Tenant: "initech", Name: "x"})); codeOf(err) != connect.CodeNotFound {
		t.Errorf("creating a group in initech: %v, want NotFound", err)
	}
	if _, err := m.store.LoadTenant(t.Context(), "initech"); !errors.Is(err, datastore.ErrTenantNotProvisioned) {
		t.Errorf("initech after the calls: %v, want still not provisioned", err)
	}
}

// Who is an Admin is read in the request's own transaction, so a grant or a
// revocation another replica wrote counts at once, before this replica's
// snapshot hears of it.
func TestManagementReadsAdminFromTheDatabase(t *testing.T) {
	m := seedManagement(t)
	listRoles := func(token string) error {
		_, err := m.roles.ListRoles(t.Context(), as(token, &latchkeyv1.ListRolesRequest{Tenant: "acme"}))
		return err
	}
	var bobAdmin datastore.Binding
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		var err error
		bobAdmin, err = tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "admin", MemberType: engine.MemberUser, MemberID: bob.ID})
		return err
	})
	if err := listRoles("bob"); err != nil {
		t.Fatalf("bob, just made an Admin: %v", err)
	}
	m.storeWrite(t, func(tx datastore.TenantTx) error { return tx.DeleteBinding(t.Context(), bobAdmin.ID) })
	if got := codeOf(listRoles("bob")); got != connect.CodePermissionDenied {
		t.Errorf("bob, just revoked: %v, want PermissionDenied", got)
	}
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		_, err := tx.SetSubjectActive(t.Context(), derek, false)
		if err != nil {
			return err
		}
		// Keep an Admin, so the guard allows deactivating derek.
		_, err = tx.SetSubjectActive(t.Context(), eve, true)
		return err
	})
	if got := codeOf(listRoles("derek")); got != connect.CodePermissionDenied {
		t.Errorf("derek, just deactivated: %v, want PermissionDenied", got)
	}
}

// security.mdx: "An Admin must also be known". Everyone holding Admin makes
// every known, active user an Admin, but never a user acme has not seen.
func TestManagementAdminMustBeKnown(t *testing.T) {
	m := seedManagement(t)
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		// robot is a known, active service, and services are never in Everyone.
		if _, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: robot}); err != nil {
			return err
		}
		_, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "admin", MemberType: engine.MemberGroup, MemberID: m.everyoneID})
		return err
	})
	for token, want := range map[string]connect.Code{
		"bob": 0, "alice": connect.CodePermissionDenied, "eve": connect.CodePermissionDenied, "robot": connect.CodePermissionDenied,
	} {
		_, err := m.subjects.ListSubjects(t.Context(), as(token, &latchkeyv1.ListSubjectsRequest{Tenant: "acme"}))
		if got := codeOf(err); got != want {
			t.Errorf("%s with Everyone -> Admin: %v, want %v", token, got, want)
		}
	}
}

// security.mdx's Admin UI section: the guard against removing the last
// Admin comes back from the server as an error.
func TestManagementKeepsAnAdmin(t *testing.T) {
	m := seedManagement(t)
	resp, err := m.bindings.ListBindings(t.Context(), as("derek", &latchkeyv1.ListBindingsRequest{
		Tenant: "acme", Role: "admin", Member: memberSubject(derek),
	}))
	if err != nil || len(resp.Msg.GetBindings()) != 1 {
		t.Fatalf("derek's Admin binding: %v, %v", resp, err)
	}
	derekAdmin := resp.Msg.GetBindings()[0].GetId()
	removals := map[string]func() error{
		"deleting his binding": func() error {
			_, err := m.bindings.DeleteBinding(t.Context(), as("derek", &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: derekAdmin}))
			return err
		},
		"deactivating himself": func() error {
			_, err := m.subjects.SetSubjectActive(t.Context(), as("derek", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: subject(derek)}))
			return err
		},
	}
	// eve's Admin binding does not count while she is deactivated.
	for name, remove := range removals {
		if got := codeOf(remove()); got != connect.CodeFailedPrecondition {
			t.Errorf("the last Admin %s: %v, want FailedPrecondition", name, got)
		}
	}
	// With eve active again, derek may step down.
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		_, err := tx.SetSubjectActive(t.Context(), eve, true)
		return err
	})
	if err := removals["deleting his binding"](); err != nil {
		t.Errorf("deleting derek's binding with eve still an Admin: %v", err)
	}
}

// Built-in roles and the Everyone group are read only, and the store's
// refusals reach the caller as FailedPrecondition and AlreadyExists.
func TestManagementBuiltinsAreReadOnly(t *testing.T) {
	m := seedManagement(t)
	ctx := t.Context()
	for name, c := range map[string]struct {
		call func() error
		want connect.Code
	}{
		"updating admin": {func() error {
			_, err := m.roles.UpdateRole(ctx, as("derek", &latchkeyv1.UpdateRoleRequest{Tenant: "acme", Role: "admin"}))
			return err
		}, connect.CodeFailedPrecondition},
		"deleting viewer": {func() error {
			_, err := m.roles.DeleteRole(ctx, as("derek", &latchkeyv1.DeleteRoleRequest{Tenant: "acme", Role: "viewer"}))
			return err
		}, connect.CodeFailedPrecondition},
		"creating a role named creator": {func() error {
			_, err := m.roles.CreateRole(ctx, as("derek", &latchkeyv1.CreateRoleRequest{Tenant: "acme", Name: "creator"}))
			return err
		}, connect.CodeAlreadyExists},
		"renaming Everyone": {func() error {
			_, err := m.groups.UpdateGroup(ctx, as("derek", &latchkeyv1.UpdateGroupRequest{Tenant: "acme", GroupId: m.everyoneID, Name: "All"}))
			return err
		}, connect.CodeFailedPrecondition},
		"adding to Everyone": {func() error {
			_, err := m.groups.AddMembers(ctx, as("derek", &latchkeyv1.AddMembersRequest{Tenant: "acme", GroupId: m.everyoneID, Subjects: []*latchkeyv1.Subject{subject(bob)}}))
			return err
		}, connect.CodeFailedPrecondition},
		"creating another Everyone": {func() error {
			_, err := m.groups.CreateGroup(ctx, as("derek", &latchkeyv1.CreateGroupRequest{Tenant: "acme", Name: "everyone"}))
			return err
		}, connect.CodeAlreadyExists},
	} {
		if got := codeOf(c.call()); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// security.mdx: a domain owner may "purge bindings on its own kinds", and
// no one else may, tenant Admins included, nor staff acting as the owner,
// since a caller acting as someone else may only read. It works in a tenant
// with no Admin, since the last-Admin guard only keeps one a tenant had.
func TestPurgeResourceRules(t *testing.T) {
	m := seedManagement(t)
	if _, err := m.tenants.EnsureTenant(t.Context(), as("filament", &latchkeyv1.EnsureTenantRequest{Tenant: "initech"})); err != nil {
		t.Fatal(err)
	}
	if _, err := m.store.WriteTenant(t.Context(), "initech", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		if _, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: ivan}); err != nil {
			return err
		}
		_, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "creator", MemberType: engine.MemberUser, MemberID: ivan.ID, Kind: pipeline, ResourceID: "gone"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	purge := func(token, tenant, kind string) (*latchkeyv1.PurgeResourceResponse, error) {
		resp, err := m.bindings.PurgeResource(t.Context(), as(token, &latchkeyv1.PurgeResourceRequest{Tenant: tenant, Kind: kind, ResourceId: "p1"}))
		if err != nil {
			return nil, err
		}
		return resp.Msg, nil
	}
	for _, c := range []struct{ token, kind, why string }{
		{"alchemy", pipeline, "another domain's owner"},
		{"derek", pipeline, "acme's Admin"},
		{"tenant-filament", pipeline, "the owner's id from inside acme"},
		{"ops", pipeline, "an operator"},
		{"filament", "alchemy.function", "the owner, on another domain's kind"},
		{"filament", "filament", "the owner, with no kind type"},
		{"filament", "filament.", "the owner, with an empty kind type"},
		{"filament-as-staff", pipeline, "staff acting as the owner"},
	} {
		if _, err := purge(c.token, "acme", c.kind); codeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v, want PermissionDenied", c.why, err)
		}
	}
	resp, err := purge("filament", "acme", pipeline)
	if err != nil || resp.GetRevision() <= m.rev {
		t.Fatalf("the owner purging p1: %v, %v", resp, err)
	}
	list, err := m.bindings.ListBindings(t.Context(), as("derek", &latchkeyv1.ListBindingsRequest{Tenant: "acme", Scope: resourceScope(pipeline, "p1")}))
	if err != nil || len(list.Msg.GetBindings()) != 0 {
		t.Errorf("p1's bindings after the purge: %v, %v", list, err)
	}
	if _, err := m.bindings.PurgeResource(t.Context(), as("filament", &latchkeyv1.PurgeResourceRequest{Tenant: "initech", Kind: pipeline, ResourceId: "gone"})); err != nil {
		t.Errorf("purging in a tenant with no Admin: %v", err)
	}

	// Each owner purges its own domain's kinds, as itself.
	register(t, m.api, "alchemy", &latchkeyv1.RegisterDomainRequest{Domain: "alchemy", Version: "1.0.0", Kinds: []*latchkeyv1.Kind{
		{Name: "alchemy.function", Actions: []latchkeyv1.Action{read, invoke}, ResourceScoped: true},
	}})
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		_, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "creator", MemberType: engine.MemberUser, MemberID: bob.ID, Kind: "alchemy.function", ResourceID: "f1"})
		return err
	})
	own, err := m.bindings.PurgeResource(t.Context(), as("alchemy", &latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: "alchemy.function", ResourceId: "f1"}))
	if err != nil || own.Msg.GetRevision() == 0 {
		t.Errorf("alchemy purging its own function: %v, %v", own, err)
	}
}

// A replica still running an older LATCHKEY_DOMAINS lets the former owner
// past the rule, but the purge checks the owner the database records, which
// a newer replica has already changed (here to alchemy), so the purge is
// refused and nothing is deleted.
func TestPurgeChecksTheStoredOwner(t *testing.T) {
	m := seedManagement(t)
	if _, err := m.store.WriteInstance(t.Context(), datastore.Actor{ID: "config"}, func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(t.Context(), map[string]engine.Subject{"filament": alchemy})
	}); err != nil {
		t.Fatal(err)
	}
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		_, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "creator", MemberType: engine.MemberUser, MemberID: bob.ID, Kind: pipeline, ResourceID: "kept"})
		return err
	})
	_, err := m.bindings.PurgeResource(t.Context(), as("filament", &latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: pipeline, ResourceId: "kept"}))
	if codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("the former owner purging: %v, want PermissionDenied", err)
	}
	// The other way round: alchemy, now filament's stored owner, is refused
	// by a server whose configuration names filament. The store would allow
	// it, so only the rule refuses.
	_, err = m.bindings.PurgeResource(t.Context(), as("alchemy", &latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: pipeline, ResourceId: "kept"}))
	if codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("the stored owner this server is not configured with: %v, want PermissionDenied", err)
	}
	list, err := m.bindings.ListBindings(t.Context(), as("derek", &latchkeyv1.ListBindingsRequest{Tenant: "acme", Scope: resourceScope(pipeline, "kept")}))
	if err != nil || len(list.Msg.GetBindings()) != 1 {
		t.Errorf("the resource's bindings after refused purges: %v, %v", list, err)
	}
}

// The management API's responses, filters, pages and errors.
func TestManagementResponses(t *testing.T) {
	m := seedManagement(t)
	ctx := t.Context()

	t.Run("roles", func(t *testing.T) {
		resp, err := m.roles.ListRoles(ctx, as("derek", &latchkeyv1.ListRolesRequest{Tenant: "acme"}))
		if err != nil {
			t.Fatal(err)
		}
		roles := resp.Msg.GetRoles()
		var names []string
		for _, r := range roles {
			names = append(names, r.GetName())
		}
		if !slices.Equal(names, []string{"admin", "creator", "viewer", "editor"}) || resp.Msg.GetRevision() == 0 {
			t.Fatalf("ListRoles = %v at %d", names, resp.Msg.GetRevision())
		}
		// A built-in role's permissions are what it holds on the kinds
		// registered now, retired ones left out.
		viewer := roles[2]
		wantViewer := []string{pipeline + ":ACTION_READ", run + ":ACTION_READ"}
		if !viewer.GetBuiltin() || !slices.Equal(permissionsOf(viewer), wantViewer) {
			t.Errorf("viewer = %v, want builtin with %v", viewer, wantViewer)
		}
		if editor := roles[3]; editor.GetBuiltin() || !slices.Equal(permissionsOf(editor), []string{pipeline + ":ACTION_UPDATE"}) {
			t.Errorf("editor = %v", editor)
		}
		page, err := m.roles.ListRoles(ctx, as("derek", &latchkeyv1.ListRolesRequest{Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{PageSize: 3}}))
		if err != nil || len(page.Msg.GetRoles()) != 3 || page.Msg.GetPagination().GetTotal() != 4 || page.Msg.GetPagination().NextCursor == nil {
			t.Errorf("first page of 3: %v, %v", page, err)
		}
		next, err := m.roles.ListRoles(ctx, as("derek", &latchkeyv1.ListRolesRequest{Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{
			PageSize: 3, Cursor: page.Msg.GetPagination().NextCursor,
		}}))
		if err != nil || len(next.Msg.GetRoles()) != 1 || next.Msg.GetRoles()[0].GetName() != "editor" {
			t.Errorf("second page: %v, %v", next, err)
		}

		created, err := m.roles.CreateRole(ctx, as("derek", &latchkeyv1.CreateRoleRequest{
			Tenant: "acme", Name: "runner", Description: "Runs pipelines", Permissions: []*latchkeyv1.Permission{{KindPattern: "filament.*", Action: invoke}},
		}))
		if err != nil || created.Msg.GetRole().GetName() != "runner" || created.Msg.GetRevision() <= resp.Msg.GetRevision() {
			t.Fatalf("CreateRole = %v, %v", created, err)
		}
		got, err := m.roles.GetRole(ctx, as("derek", &latchkeyv1.GetRoleRequest{Tenant: "acme", Role: "runner"}))
		if err != nil || got.Msg.GetRole().GetDescription() != "Runs pipelines" || got.Msg.GetRevision() != created.Msg.GetRevision() {
			t.Errorf("GetRole(runner) = %v, %v", got, err)
		}
		if _, err := m.roles.GetRole(ctx, as("derek", &latchkeyv1.GetRoleRequest{Tenant: "acme", Role: "nope"})); codeOf(err) != connect.CodeNotFound {
			t.Errorf("GetRole(nope): %v, want NotFound", err)
		}

		// Every read of a custom role carries its etag, and a built-in
		// role, which cannot be updated, has none.
		if etag := got.Msg.GetRole().GetEtag(); etag == "" || etag != created.Msg.GetRole().GetEtag() || viewer.GetEtag() != "" {
			t.Fatalf("runner's etag is %q when read and %q when created, and viewer's is %q", etag, created.Msg.GetRole().GetEtag(), viewer.GetEtag())
		}
		// Two Admins edit runner from the same read. The first lands. The
		// second would undo it unseen, so it is refused until it reads again.
		edit := func(description, etag string) (*connect.Response[latchkeyv1.UpdateRoleResponse], error) {
			return m.roles.UpdateRole(ctx, as("derek", &latchkeyv1.UpdateRoleRequest{
				Tenant: "acme", Role: "runner", Description: description, Etag: etag,
				Permissions: []*latchkeyv1.Permission{{KindPattern: "filament.*", Action: invoke}},
			}))
		}
		read := got.Msg.GetRole().GetEtag()
		first, err := edit("First", read)
		if err != nil || first.Msg.GetRole().GetDescription() != "First" || first.Msg.GetRole().GetEtag() == read {
			t.Fatalf("the first edit = %v, %v, want it applied with a new etag", first, err)
		}
		if _, err := edit("Second", read); codeOf(err) != connect.CodeAborted {
			t.Fatalf("an edit from a stale read: %v, want Aborted", err)
		}
		if _, err := edit("Second", ""); codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("an edit with no etag: %v, want InvalidArgument", err)
		}
		again, err := m.roles.GetRole(ctx, as("derek", &latchkeyv1.GetRoleRequest{Tenant: "acme", Role: "runner"}))
		if err != nil || again.Msg.GetRole().GetDescription() != "First" || again.Msg.GetRole().GetEtag() != first.Msg.GetRole().GetEtag() {
			t.Fatalf("after the refused edits runner = %v, %v, want the first edit kept", again, err)
		}
		if second, err := edit("Second", again.Msg.GetRole().GetEtag()); err != nil || second.Msg.GetRole().GetDescription() != "Second" {
			t.Fatalf("an edit from a fresh read = %v, %v", second, err)
		}
		if _, err := m.roles.CreateRole(ctx, as("derek", &latchkeyv1.CreateRoleRequest{
			Tenant: "acme", Name: "bad", Permissions: []*latchkeyv1.Permission{{KindPattern: pipeline}},
		})); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("a permission with no action: %v, want InvalidArgument", err)
		}
	})

	t.Run("bindings", func(t *testing.T) {
		// Hold acme in the snapshot first, so the check below shows whether
		// the write brought it up to date, not a first load.
		before := m.check(t, "filament", m.on(bob, pipeline, update, "p2"))
		if before.GetAllowed() {
			t.Fatalf("bob updating p2 before any grant: %v", before)
		}
		created, err := m.bindings.CreateBinding(ctx, as("derek", &latchkeyv1.CreateBindingRequest{
			Tenant: "acme", Role: "editor", Member: memberSubject(bob), Scope: resourceScope(pipeline, "p2"),
		}))
		if err != nil {
			t.Fatal(err)
		}
		b := created.Msg.GetBinding()
		if b.GetRole() != "editor" || b.GetCreatedBy() != "user:derek" || !b.GetCreatedAt().IsValid() || b.GetScope().GetResource().GetId() != "p2" {
			t.Errorf("created binding = %v", b)
		}
		// This replica caught up as the write returned, so even a check that
		// names no revision, as the UI's Check access sends, sees it.
		explained, err := m.authz.ExplainAccess(ctx, as("derek", &latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: subject(bob)}))
		if err != nil || !slices.ContainsFunc(explained.Msg.GetBindings(), func(e *latchkeyv1.EffectiveBinding) bool { return e.GetBinding().GetId() == b.GetId() }) {
			t.Errorf("ExplainAccess(bob) right after the grant: %v, %v", explained, err)
		}
		// The write is checked on the very next request, at its revision.
		check := m.check(t, "filament", &latchkeyv1.CheckRequest{
			Tenant: "acme", Subject: subject(bob), Kind: pipeline, Action: update, ResourceId: "p2", MinRevision: created.Msg.GetRevision(),
		})
		if !check.GetAllowed() || check.GetBindingId() != b.GetId() {
			t.Errorf("bob updating p2 after the grant: %v", check)
		}

		for name, c := range map[string]struct {
			req  *latchkeyv1.ListBindingsRequest
			want []string
		}{
			"bob's":          {&latchkeyv1.ListBindingsRequest{Member: memberSubject(bob)}, []string{m.bobOnP1ID, b.GetId()}},
			"editor's":       {&latchkeyv1.ListBindingsRequest{Role: "editor"}, []string{b.GetId()}},
			"on p2":          {&latchkeyv1.ListBindingsRequest{Scope: resourceScope(pipeline, "p2")}, []string{b.GetId()}},
			"Everyone's":     {&latchkeyv1.ListBindingsRequest{Member: memberGroup(m.everyoneID)}, []string{m.viewerID}},
			"viewer, tenant": {&latchkeyv1.ListBindingsRequest{Role: "viewer", Scope: tenantScope()}, []string{m.viewerID}},
		} {
			c.req.Tenant = "acme"
			resp, err := m.bindings.ListBindings(ctx, as("derek", c.req))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			var ids []string
			for _, b := range resp.Msg.GetBindings() {
				ids = append(ids, b.GetId())
			}
			if !slices.Equal(ids, c.want) {
				t.Errorf("%s bindings = %v, want %v", name, ids, c.want)
			}
		}
		if _, err := m.bindings.ListBindings(ctx, as("derek", &latchkeyv1.ListBindingsRequest{
			Tenant: "acme", Scope: &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: pipeline}}},
		})); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("a resource filter with no id: %v, want InvalidArgument", err)
		}
		if _, err := m.bindings.CreateBinding(ctx, as("derek", &latchkeyv1.CreateBindingRequest{
			Tenant: "acme", Role: "viewer", Member: memberSubject(alice), Scope: tenantScope(),
		})); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("binding a subject acme does not know: %v, want InvalidArgument", err)
		}
		if _, err := m.bindings.DeleteBinding(ctx, as("derek", &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: b.GetId()})); err != nil {
			t.Errorf("DeleteBinding: %v", err)
		}
		if _, err := m.bindings.DeleteBinding(ctx, as("derek", &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: "not-an-id"})); codeOf(err) != connect.CodeNotFound {
			t.Errorf("deleting a binding that is not there: %v, want NotFound", err)
		}
	})

	t.Run("groups", func(t *testing.T) {
		created, err := m.groups.CreateGroup(ctx, as("derek", &latchkeyv1.CreateGroupRequest{Tenant: "acme", Name: "Platform"}))
		if err != nil || created.Msg.GetGroup().GetSource() != latchkeyv1.GroupSource_GROUP_SOURCE_MANUAL {
			t.Fatalf("CreateGroup = %v, %v", created, err)
		}
		id := created.Msg.GetGroup().GetId()
		if _, err := m.groups.AddMembers(ctx, as("derek", &latchkeyv1.AddMembersRequest{Tenant: "acme", GroupId: id, Subjects: []*latchkeyv1.Subject{subject(bob), subject(derek)}})); err != nil {
			t.Fatal(err)
		}
		members, err := m.groups.ListMembers(ctx, as("derek", &latchkeyv1.ListMembersRequest{Tenant: "acme", GroupId: id}))
		if err != nil || len(members.Msg.GetSubjects()) != 2 || members.Msg.GetSubjects()[0].GetId() != "bob" {
			t.Errorf("ListMembers(Platform) = %v, %v", members, err)
		}
		// Everyone's members are the active users: derek and bob, not eve.
		everyone, err := m.groups.ListMembers(ctx, as("derek", &latchkeyv1.ListMembersRequest{Tenant: "acme", GroupId: m.everyoneID}))
		if err != nil || len(everyone.Msg.GetSubjects()) != 2 {
			t.Errorf("ListMembers(Everyone) = %v, %v", everyone, err)
		}
		renamed, err := m.groups.UpdateGroup(ctx, as("derek", &latchkeyv1.UpdateGroupRequest{Tenant: "acme", GroupId: id, Name: "Platform team"}))
		if err != nil || renamed.Msg.GetGroup().GetName() != "Platform team" {
			t.Errorf("UpdateGroup = %v, %v", renamed, err)
		}
		found, err := m.groups.ListGroups(ctx, as("derek", &latchkeyv1.ListGroupsRequest{Tenant: "acme", Search: "TEAM"}))
		if err != nil || len(found.Msg.GetGroups()) != 1 || found.Msg.GetGroups()[0].GetId() != id {
			t.Errorf("ListGroups(TEAM) = %v, %v", found, err)
		}
		all, err := m.groups.ListGroups(ctx, as("derek", &latchkeyv1.ListGroupsRequest{Tenant: "acme"}))
		if err != nil || all.Msg.GetGroups()[0].GetSource() != latchkeyv1.GroupSource_GROUP_SOURCE_BUILTIN || all.Msg.GetGroups()[0].GetName() != "Everyone" {
			t.Errorf("ListGroups = %v, %v; want Everyone first", all, err)
		}
		if _, err := m.groups.RemoveMembers(ctx, as("derek", &latchkeyv1.RemoveMembersRequest{Tenant: "acme", GroupId: id, Subjects: []*latchkeyv1.Subject{subject(bob)}})); err != nil {
			t.Errorf("RemoveMembers: %v", err)
		}
		if _, err := m.groups.DeleteGroup(ctx, as("derek", &latchkeyv1.DeleteGroupRequest{Tenant: "acme", GroupId: id})); err != nil {
			t.Errorf("DeleteGroup: %v", err)
		}
		if _, err := m.groups.ListMembers(ctx, as("derek", &latchkeyv1.ListMembersRequest{Tenant: "acme", GroupId: id})); codeOf(err) != connect.CodeNotFound {
			t.Errorf("a deleted group's members: %v, want NotFound", err)
		}
	})

	t.Run("subjects", func(t *testing.T) {
		ada := engine.Subject{Type: engine.User, ID: "ada"}
		added, err := m.subjects.AddSubject(ctx, as("derek", &latchkeyv1.AddSubjectRequest{
			Tenant: "acme", Subject: subject(ada), DisplayName: "Ada Lovelace", Email: "ada@example.com",
		}))
		rec := added.Msg.GetSubject()
		if err != nil || rec.GetSource() != latchkeyv1.SubjectSource_SUBJECT_SOURCE_MANUAL || !rec.GetActive() || rec.GetEmail() != "ada@example.com" {
			t.Fatalf("AddSubject = %v, %v", added, err)
		}
		if _, err := m.subjects.AddSubject(ctx, as("derek", &latchkeyv1.AddSubjectRequest{Tenant: "acme", Subject: subject(ada)})); codeOf(err) != connect.CodeAlreadyExists {
			t.Errorf("adding ada twice: %v, want AlreadyExists", err)
		}
		found, err := m.subjects.ListSubjects(ctx, as("derek", &latchkeyv1.ListSubjectsRequest{Tenant: "acme", Search: "lovelace"}))
		if err != nil || len(found.Msg.GetSubjects()) != 1 || found.Msg.GetSubjects()[0].GetDisplayName() != "Ada Lovelace" {
			t.Errorf("ListSubjects(lovelace) = %v, %v", found, err)
		}
		off, err := m.subjects.SetSubjectActive(ctx, as("derek", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: subject(ada)}))
		if err != nil || off.Msg.GetSubject().GetActive() {
			t.Errorf("deactivating ada = %v, %v", off, err)
		}
		got, err := m.subjects.GetSubject(ctx, as("derek", &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: subject(ada)}))
		if err != nil || got.Msg.GetSubject().GetActive() || got.Msg.GetRevision() != off.Msg.GetRevision() {
			t.Errorf("GetSubject(ada) = %v, %v", got, err)
		}
		if _, err := m.subjects.GetSubject(ctx, as("derek", &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: subject(alice)})); codeOf(err) != connect.CodeNotFound {
			t.Errorf("GetSubject(alice): %v, want NotFound", err)
		}
		if _, err := m.subjects.GetSubject(ctx, as("derek", &latchkeyv1.GetSubjectRequest{Tenant: "acme"})); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("GetSubject with no subject: %v, want InvalidArgument", err)
		}
	})

	t.Run("pagination", func(t *testing.T) {
		bad := "not base64!"
		if _, err := m.subjects.ListSubjects(ctx, as("derek", &latchkeyv1.ListSubjectsRequest{Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{Cursor: &bad}})); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("a bad cursor: %v, want InvalidArgument", err)
		}
		resp, err := m.subjects.ListSubjects(ctx, as("derek", &latchkeyv1.ListSubjectsRequest{Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{PageSize: 1}}))
		if err != nil || len(resp.Msg.GetSubjects()) != 1 || resp.Msg.GetPagination().PreviousCursor != nil || resp.Msg.GetPagination().NextCursor == nil {
			t.Errorf("first page of 1: %v, %v", resp, err)
		}
		// Past the end, the page is empty and the previous page is the last
		// one with anything on it.
		total := int(resp.Msg.GetPagination().GetTotal())
		far := encodeOffset(1 << 30)
		past, err := m.subjects.ListSubjects(ctx, as("derek", &latchkeyv1.ListSubjectsRequest{Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{PageSize: 2, Cursor: &far}}))
		if err != nil || len(past.Msg.GetSubjects()) != 0 || past.Msg.GetPagination().GetPreviousCursor() != encodeOffset(total-2) {
			t.Errorf("a page past the end: %v, %v; want previous cursor %s", past, err, encodeOffset(total-2))
		}
	})
}

func permissionsOf(r *latchkeyv1.Role) []string {
	var out []string
	for _, p := range r.GetPermissions() {
		out = append(out, p.GetKindPattern()+":"+p.GetAction().String())
	}
	return out
}
