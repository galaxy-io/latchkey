package server

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// roleService implements RoleService: the built-in roles and a tenant's
// custom roles. Reads answer from the snapshot.
type roleService struct{ *Server }

var _ latchkeyv1connect.RoleServiceHandler = roleService{}

// ListRoles lists the built-in roles, most access first, then the custom
// roles by name.
func (r roleService) ListRoles(_ context.Context, req *connect.Request[latchkeyv1.ListRolesRequest]) (*connect.Response[latchkeyv1.ListRolesResponse], error) {
	snap := r.snap.Current()
	tenant, err := tenantOf(snap, req.Msg.GetTenant())
	if err != nil {
		return nil, err
	}
	roles := make([]*latchkeyv1.Role, 0, len(engine.BuiltinRoleOrder)+len(tenant.Roles))
	for _, id := range engine.BuiltinRoleOrder {
		roles = append(roles, protoRole(engine.BuiltinRoles[id], snap.Kinds))
	}
	custom := slices.SortedFunc(maps.Values(tenant.Roles), func(a, b engine.Role) int { return cmp.Compare(a.Name, b.Name) })
	for _, role := range custom {
		roles = append(roles, protoRole(role, snap.Kinds))
	}
	page, pagination, err := paginate(roles, req.Msg.GetPagination())
	if err != nil {
		return nil, invalid(err)
	}
	return connect.NewResponse(&latchkeyv1.ListRolesResponse{
		Roles:      page,
		Pagination: pagination,
		Revision:   tenant.Revision,
	}), nil
}

func (r roleService) GetRole(_ context.Context, req *connect.Request[latchkeyv1.GetRoleRequest]) (*connect.Response[latchkeyv1.GetRoleResponse], error) {
	snap := r.snap.Current()
	tenant, err := tenantOf(snap, req.Msg.GetTenant())
	if err != nil {
		return nil, err
	}
	role, ok := roleNamed(tenant, req.Msg.GetRole())
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("role %q", req.Msg.GetRole()))
	}
	return connect.NewResponse(&latchkeyv1.GetRoleResponse{
		Role:     protoRole(role, snap.Kinds),
		Revision: tenant.Revision,
	}), nil
}

func (r roleService) CreateRole(ctx context.Context, req *connect.Request[latchkeyv1.CreateRoleRequest]) (*connect.Response[latchkeyv1.CreateRoleResponse], error) {
	spec, err := roleSpec(req.Msg.GetName(), req.Msg.GetDescription(), req.Msg.GetPermissions())
	if err != nil {
		return nil, invalid(err)
	}
	var role datastore.Role
	rev, err := r.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		role, err = tx.CreateRole(ctx, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.CreateRoleResponse{Role: protoRole(role.Role, nil), Revision: rev}), nil
}

func (r roleService) UpdateRole(ctx context.Context, req *connect.Request[latchkeyv1.UpdateRoleRequest]) (*connect.Response[latchkeyv1.UpdateRoleResponse], error) {
	spec, err := roleSpec(req.Msg.GetRole(), req.Msg.GetDescription(), req.Msg.GetPermissions())
	if err != nil {
		return nil, invalid(err)
	}
	var role datastore.Role
	rev, err := r.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		role, err = tx.UpdateRole(ctx, req.Msg.GetRole(), spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.UpdateRoleResponse{Role: protoRole(role.Role, nil), Revision: rev}), nil
}

func (r roleService) DeleteRole(ctx context.Context, req *connect.Request[latchkeyv1.DeleteRoleRequest]) (*connect.Response[latchkeyv1.DeleteRoleResponse], error) {
	rev, err := r.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.DeleteRole(ctx, req.Msg.GetRole())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.DeleteRoleResponse{Revision: rev}), nil
}

// writeTenant runs one management write to a tenant as the caller, then
// brings the snapshot up to it. Its error is ready to return.
func (s *Server) writeTenant(ctx context.Context, tenant string, fn func(datastore.TenantTx) error) (uint64, error) {
	rev, err := s.store.WriteTenant(ctx, tenant, actor(ctx), fn)
	if err != nil {
		return 0, apiError(ctx, err)
	}
	s.reloadTenant(ctx, tenant, rev)
	return rev, nil
}

// tenantOf is the snapshot's tenant, or NotFound.
func tenantOf(snap *engine.Snapshot, id string) (*engine.Tenant, error) {
	tenant, ok := snap.Tenants[id]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("tenant %q is not provisioned", id))
	}
	return tenant, nil
}

// roleNamed finds a built-in or custom role by name.
func roleNamed(tenant *engine.Tenant, name string) (engine.Role, bool) {
	for _, role := range engine.BuiltinRoles {
		if role.Name == name {
			return role, true
		}
	}
	for _, role := range tenant.Roles {
		if role.Name == name {
			return role, true
		}
	}
	return engine.Role{}, false
}

// roleSpec reads a custom role's permissions. The store checks the name and
// the kinds.
func roleSpec(name, description string, perms []*latchkeyv1.Permission) (datastore.RoleSpec, error) {
	spec := datastore.RoleSpec{Name: name, Description: description, Permissions: make([]engine.Permission, len(perms))}
	for i, p := range perms {
		action, ok := actionFromProto[p.GetAction()]
		if !ok {
			return datastore.RoleSpec{}, fmt.Errorf("permission on %q: unknown action %s", p.GetKindPattern(), p.GetAction())
		}
		spec.Permissions[i] = engine.Permission{KindPattern: p.GetKindPattern(), Action: action}
	}
	return spec, nil
}

// protoRole converts a role. A built-in role's permissions are computed
// from kinds; a custom role's are its own.
func protoRole(role engine.Role, kinds map[string]engine.Kind) *latchkeyv1.Role {
	perms := role.Permissions
	if role.Builtin() {
		perms = role.Grants(kinds)
	}
	out := &latchkeyv1.Role{
		Name:        role.Name,
		Description: role.Description,
		Builtin:     role.Builtin(),
		Permissions: make([]*latchkeyv1.Permission, len(perms)),
	}
	for i, p := range perms {
		out.Permissions[i] = &latchkeyv1.Permission{KindPattern: p.KindPattern, Action: actionToProto[p.Action]}
	}
	return out
}
