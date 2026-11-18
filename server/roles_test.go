package server_test

import (
	"slices"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// startTenant serves the API with Filament's kinds registered and acme
// provisioned with alice as its first Admin.
func startTenant(t *testing.T) api {
	t.Helper()
	a := start(t)
	register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: filamentKinds()})
	if _, err := a.tenants.EnsureTenant(t.Context(), as("ops", &latchkeyv1.EnsureTenantRequest{
		Tenant:     "acme",
		FirstAdmin: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "alice"},
	})); err != nil {
		t.Fatal(err)
	}
	return a
}

func pipelineEditor() []*latchkeyv1.Permission {
	return []*latchkeyv1.Permission{
		{KindPattern: "filament.pipeline", Action: latchkeyv1.Action_ACTION_UPDATE},
		{KindPattern: "filament.pipeline", Action: latchkeyv1.Action_ACTION_INVOKE},
	}
}

func roleNames(roles []*latchkeyv1.Role) []string {
	out := make([]string, len(roles))
	for i, r := range roles {
		out[i] = r.GetName()
	}
	return out
}

// Only an Admin of the tenant a request names, calling from inside it, may
// call RoleService.
func TestRoleRules(t *testing.T) {
	a := startTenant(t)
	listRoles := func(tenant string) func(string) error {
		return func(token string) error {
			_, err := a.roles.ListRoles(t.Context(), as(token, &latchkeyv1.ListRolesRequest{Tenant: tenant}))
			return err
		}
	}
	createRole := func(token string) error {
		_, err := a.roles.CreateRole(t.Context(), as(token, &latchkeyv1.CreateRoleRequest{Tenant: "acme", Name: "editor", Permissions: pipelineEditor()}))
		return err
	}
	for _, tc := range []struct {
		name  string
		call  func(token string) error
		token string
		want  connect.Code
	}{
		{"no token", listRoles("acme"), "", connect.CodeUnauthenticated},
		{"admin lists", listRoles("acme"), "alice", 0},
		{"admin creates", createRole, "alice", 0},
		{"member who is not an admin", listRoles("acme"), "bob", connect.CodePermissionDenied},
		{"member who is not an admin creates", createRole, "bob", connect.CodePermissionDenied},
		{"admin names another tenant", listRoles("globex"), "alice", connect.CodePermissionDenied},
		{"admin's id from another tenant", listRoles("acme"), "alice-globex", connect.CodePermissionDenied},
		{"operator", listRoles("acme"), "ops", connect.CodePermissionDenied},
		{"domain owner", listRoles("acme"), "filament", connect.CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := codeOf(tc.call(tc.token)); got != tc.want {
				t.Errorf("code = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRoles(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()

	list, err := a.roles.ListRoles(ctx, as("alice", &latchkeyv1.ListRolesRequest{Tenant: "acme"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := roleNames(list.Msg.GetRoles()); !slices.Equal(got, []string{"admin", "creator", "viewer"}) {
		t.Fatalf("roles = %v, want the built-ins", got)
	}
	viewer := list.Msg.GetRoles()[2]
	if !viewer.GetBuiltin() || viewer.GetDescription() == "" || len(viewer.GetPermissions()) != 2 {
		t.Errorf("viewer = %v, want built in, described, reading pipelines and runs", viewer)
	}

	created, err := a.roles.CreateRole(ctx, as("alice", &latchkeyv1.CreateRoleRequest{
		Tenant: "acme", Name: "pipeline-editor", Description: "Edits and runs pipelines", Permissions: pipelineEditor(),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if created.Msg.GetRevision() <= list.Msg.GetRevision() {
		t.Errorf("create revision = %d, want above %d", created.Msg.GetRevision(), list.Msg.GetRevision())
	}

	// The write is in the snapshot before CreateRole returns.
	got, err := a.roles.GetRole(ctx, as("alice", &latchkeyv1.GetRoleRequest{Tenant: "acme", Role: "pipeline-editor"}))
	if err != nil {
		t.Fatal(err)
	}
	if r := got.Msg.GetRole(); r.GetBuiltin() || r.GetDescription() != "Edits and runs pipelines" || len(r.GetPermissions()) != 2 {
		t.Errorf("role = %v", r)
	}
	if got.Msg.GetRevision() != created.Msg.GetRevision() {
		t.Errorf("get revision = %d, want %d", got.Msg.GetRevision(), created.Msg.GetRevision())
	}

	updated, err := a.roles.UpdateRole(ctx, as("alice", &latchkeyv1.UpdateRoleRequest{
		Tenant: "acme", Role: "pipeline-editor", Description: "Edits pipelines", Permissions: pipelineEditor()[:1],
	}))
	if err != nil {
		t.Fatal(err)
	}
	if r := updated.Msg.GetRole(); r.GetDescription() != "Edits pipelines" || len(r.GetPermissions()) != 1 {
		t.Errorf("updated role = %v", r)
	}

	list, err = a.roles.ListRoles(ctx, as("alice", &latchkeyv1.ListRolesRequest{
		Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{PageSize: 3, Cursor: proto.String(encodeOffset(3))},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := roleNames(list.Msg.GetRoles()); !slices.Equal(got, []string{"pipeline-editor"}) || list.Msg.GetPagination().GetTotal() != 4 {
		t.Errorf("second page = %v of %d, want the custom role of 4", got, list.Msg.GetPagination().GetTotal())
	}

	if _, err := a.roles.DeleteRole(ctx, as("alice", &latchkeyv1.DeleteRoleRequest{Tenant: "acme", Role: "pipeline-editor"})); err != nil {
		t.Fatal(err)
	}
	_, err = a.roles.GetRole(ctx, as("alice", &latchkeyv1.GetRoleRequest{Tenant: "acme", Role: "pipeline-editor"}))
	if codeOf(err) != connect.CodeNotFound {
		t.Errorf("get after delete: code = %v, want NotFound", codeOf(err))
	}
}

func TestRoleErrors(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	create := func(name string, perms []*latchkeyv1.Permission) error {
		_, err := a.roles.CreateRole(ctx, as("alice", &latchkeyv1.CreateRoleRequest{Tenant: "acme", Name: name, Permissions: perms}))
		return err
	}
	if err := create("editor", pipelineEditor()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"a built-in name", create("admin", pipelineEditor()), connect.CodeAlreadyExists},
		{"a taken name", create("editor", pipelineEditor()), connect.CodeAlreadyExists},
		{"an unknown kind", create("ghost", []*latchkeyv1.Permission{{KindPattern: "filament.ghost", Action: latchkeyv1.Action_ACTION_READ}}), connect.CodeInvalidArgument},
		{"an unspecified action", create("blank", []*latchkeyv1.Permission{{KindPattern: "filament.pipeline"}}), connect.CodeInvalidArgument},
		{"get an unknown role", func() error {
			_, err := a.roles.GetRole(ctx, as("alice", &latchkeyv1.GetRoleRequest{Tenant: "acme", Role: "nope"}))
			return err
		}(), connect.CodeNotFound},
		{"update a built-in role", func() error {
			_, err := a.roles.UpdateRole(ctx, as("alice", &latchkeyv1.UpdateRoleRequest{Tenant: "acme", Role: "viewer"}))
			return err
		}(), connect.CodeFailedPrecondition},
		{"delete a built-in role", func() error {
			_, err := a.roles.DeleteRole(ctx, as("alice", &latchkeyv1.DeleteRoleRequest{Tenant: "acme", Role: "admin"}))
			return err
		}(), connect.CodeFailedPrecondition},
		{"delete an unknown role", func() error {
			_, err := a.roles.DeleteRole(ctx, as("alice", &latchkeyv1.DeleteRoleRequest{Tenant: "acme", Role: "nope"}))
			return err
		}(), connect.CodeNotFound},
	} {
		if got := codeOf(tc.err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", tc.name, got, tc.err, tc.want)
		}
	}
}
