package server

import (
	"context"
	"fmt"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// roleService implements RoleService: the built-in roles and a tenant's
// custom ones. See management.go for who may call it.
type roleService struct{ *Server }

var _ latchkeyv1connect.RoleServiceHandler = roleService{}

func (r roleService) ListRoles(ctx context.Context, req *connect.Request[latchkeyv1.ListRolesRequest]) (*connect.Response[latchkeyv1.ListRolesResponse], error) {
	page, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, err
	}
	var (
		roles []datastore.Role
		total int
	)
	rev, err := r.readAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantReadTx) error {
		roles, total, err = tx.ListRoles(ctx, page)
		return err
	})
	if err != nil {
		return nil, err
	}
	kinds := builtinKinds(r.Server)
	resp := &latchkeyv1.ListRolesResponse{Pagination: pageResponse(page, len(roles), total), Revision: rev}
	for _, role := range roles {
		resp.Roles = append(resp.Roles, protoRole(role, kinds))
	}
	return connect.NewResponse(resp), nil
}

func (r roleService) GetRole(ctx context.Context, req *connect.Request[latchkeyv1.GetRoleRequest]) (*connect.Response[latchkeyv1.GetRoleResponse], error) {
	var role datastore.Role
	rev, err := r.readAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantReadTx) error {
		var err error
		role, err = tx.GetRole(ctx, req.Msg.GetRole())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.GetRoleResponse{Role: protoRole(role, builtinKinds(r.Server)), Revision: rev}), nil
}

// builtinKinds are the kinds the built-in roles' permissions are expanded
// over: this replica's snapshot, the same kinds its checks use, not a read in
// the request's transaction. Just after a kind is registered or retired on
// another replica, they can lag until the snapshot catches up, so a listed
// built-in role may briefly name a retired kind or miss a new one. Nothing
// decides from them.
func builtinKinds(s *Server) map[string]engine.Kind {
	return s.snap.Current().Kinds
}

func (r roleService) CreateRole(ctx context.Context, req *connect.Request[latchkeyv1.CreateRoleRequest]) (*connect.Response[latchkeyv1.CreateRoleResponse], error) {
	spec, err := roleSpec(req.Msg.GetName(), req.Msg.GetDescription(), req.Msg.GetPermissions())
	if err != nil {
		return nil, err
	}
	var role datastore.Role
	rev, err := r.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		role, err = tx.CreateRole(ctx, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.CreateRoleResponse{Role: protoRole(role, nil), Revision: rev}), nil
}

func (r roleService) UpdateRole(ctx context.Context, req *connect.Request[latchkeyv1.UpdateRoleRequest]) (*connect.Response[latchkeyv1.UpdateRoleResponse], error) {
	spec, err := roleSpec(req.Msg.GetRole(), req.Msg.GetDescription(), req.Msg.GetPermissions())
	if err != nil {
		return nil, err
	}
	var role datastore.Role
	rev, err := r.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		role, err = tx.UpdateRole(ctx, req.Msg.GetRole(), spec, req.Msg.GetEtag())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.UpdateRoleResponse{Role: protoRole(role, nil), Revision: rev}), nil
}

func (r roleService) DeleteRole(ctx context.Context, req *connect.Request[latchkeyv1.DeleteRoleRequest]) (*connect.Response[latchkeyv1.DeleteRoleResponse], error) {
	rev, err := r.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.DeleteRole(ctx, req.Msg.GetRole())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.DeleteRoleResponse{Revision: rev}), nil
}

// roleSpec reads a role write's name, description and permissions.
func roleSpec(name, description string, perms []*latchkeyv1.Permission) (datastore.RoleSpec, error) {
	spec := datastore.RoleSpec{Name: name, Description: description}
	for _, p := range perms {
		action, ok := actionFromProto[p.GetAction()]
		if !ok {
			return datastore.RoleSpec{}, invalid(fmt.Errorf("permission on %q has no valid action", p.GetKindPattern()))
		}
		spec.Permissions = append(spec.Permissions, engine.Permission{KindPattern: p.GetKindPattern(), Action: action})
	}
	return spec, nil
}

// protoRole is a role as the API shows it. A built-in role's permissions
// are what it holds on kinds, the registered kinds now.
func protoRole(r datastore.Role, kinds map[string]engine.Kind) *latchkeyv1.Role {
	perms := r.Permissions
	if r.Builtin() {
		perms = r.Grants(kinds)
	}
	pr := &latchkeyv1.Role{Name: r.Name, Description: r.Description, Builtin: r.Builtin()}
	if !r.Builtin() {
		pr.Etag = r.ETag()
	}
	for _, p := range perms {
		pr.Permissions = append(pr.Permissions, &latchkeyv1.Permission{KindPattern: p.KindPattern, Action: actionToProto[p.Action]})
	}
	return pr
}
