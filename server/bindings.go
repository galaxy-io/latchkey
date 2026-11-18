package server

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// bindingService implements BindingService: who holds which role where.
// Reads answer from the snapshot.
type bindingService struct{ *Server }

var _ latchkeyv1connect.BindingServiceHandler = bindingService{}

func (b bindingService) CreateBinding(ctx context.Context, req *connect.Request[latchkeyv1.CreateBindingRequest]) (*connect.Response[latchkeyv1.CreateBindingResponse], error) {
	memberType, memberID, err := memberOf(req.Msg.GetMember())
	if err != nil {
		return nil, invalid(err)
	}
	kind, resourceID, err := scopeOf(req.Msg.GetScope())
	if err != nil {
		return nil, invalid(err)
	}
	spec := datastore.BindingSpec{Role: req.Msg.GetRole(), MemberType: memberType, MemberID: memberID, Kind: kind, ResourceID: resourceID}
	var binding datastore.Binding
	rev, err := b.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		binding, err = tx.CreateBinding(ctx, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.CreateBindingResponse{Binding: protoBinding(binding.Binding, binding.Role), Revision: rev}), nil
}

func (b bindingService) DeleteBinding(ctx context.Context, req *connect.Request[latchkeyv1.DeleteBindingRequest]) (*connect.Response[latchkeyv1.DeleteBindingResponse], error) {
	rev, err := b.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.DeleteBinding(ctx, req.Msg.GetBindingId())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.DeleteBindingResponse{Revision: rev}), nil
}

// ListBindings lists the tenant's bindings in creation order, the order the
// engine reads them. Each filter set narrows the list. A member matches
// bindings that name it, not those it holds through a group. A role that
// does not exist matches nothing. A resource scope with no id matches every
// resource of its kind.
func (b bindingService) ListBindings(_ context.Context, req *connect.Request[latchkeyv1.ListBindingsRequest]) (*connect.Response[latchkeyv1.ListBindingsResponse], error) {
	match, err := bindingFilter(req.Msg)
	if err != nil {
		return nil, invalid(err)
	}
	tenant, err := tenantOf(b.snap.Current(), req.Msg.GetTenant())
	if err != nil {
		return nil, err
	}
	var bindings []engine.Binding
	for _, binding := range tenant.Bindings {
		if match(binding, roleName(tenant, binding.RoleID)) {
			bindings = append(bindings, binding)
		}
	}
	page, pagination, err := paginate(bindings, req.Msg.GetPagination())
	if err != nil {
		return nil, invalid(err)
	}
	out := make([]*latchkeyv1.Binding, len(page))
	for i, binding := range page {
		out[i] = protoBinding(binding, roleName(tenant, binding.RoleID))
	}
	return connect.NewResponse(&latchkeyv1.ListBindingsResponse{Bindings: out, Pagination: pagination, Revision: tenant.Revision}), nil
}

// PurgeResource deletes a deleted resource's bindings. Its revision is zero
// when there was nothing to purge.
func (b bindingService) PurgeResource(ctx context.Context, req *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error) {
	if req.Msg.GetKind() == "" || req.Msg.GetResourceId() == "" {
		return nil, invalid(errors.New("a purge needs a kind and a resource id"))
	}
	var purged int
	rev, err := b.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		var err error
		purged, err = tx.PurgeResource(ctx, req.Msg.GetKind(), req.Msg.GetResourceId())
		return err
	})
	if err != nil {
		return nil, err
	}
	if purged == 0 {
		rev = 0
	}
	return connect.NewResponse(&latchkeyv1.PurgeResourceResponse{Revision: rev}), nil
}

// bindingFilter reads ListBindings' filters into one match function, which
// takes a binding and its role's name.
func bindingFilter(req *latchkeyv1.ListBindingsRequest) (func(engine.Binding, string) bool, error) {
	var tests []func(engine.Binding, string) bool
	if req.Member != nil {
		memberType, memberID, err := memberOf(req.GetMember())
		if err != nil {
			return nil, err
		}
		tests = append(tests, func(b engine.Binding, _ string) bool {
			if b.MemberType != memberType {
				return false
			}
			// Group ids are UUIDs, which compare without case.
			if memberType == engine.MemberGroup {
				return strings.EqualFold(b.MemberID, memberID)
			}
			return b.MemberID == memberID
		})
	}
	if role := req.GetRole(); role != "" {
		tests = append(tests, func(_ engine.Binding, name string) bool { return name == role })
	}
	if req.Scope != nil {
		switch req.GetScope().GetScope().(type) {
		case *latchkeyv1.Scope_Tenant:
			tests = append(tests, func(b engine.Binding, _ string) bool { return b.TenantScoped() })
		case *latchkeyv1.Scope_Resource:
			r := req.GetScope().GetResource()
			if r.GetKind() == "" {
				return nil, errors.New("a resource scope filter needs a kind")
			}
			tests = append(tests, func(b engine.Binding, _ string) bool {
				return b.Kind == r.GetKind() && (r.GetId() == "" || b.ResourceID == r.GetId())
			})
		default:
			return nil, errors.New("scope filter needs tenant or a resource")
		}
	}
	return func(b engine.Binding, role string) bool {
		for _, test := range tests {
			if !test(b, role) {
				return false
			}
		}
		return true
	}, nil
}

// roleName names a binding's role: a built-in, or one of the tenant's own.
func roleName(tenant *engine.Tenant, roleID string) string {
	if role, ok := engine.BuiltinRoles[roleID]; ok {
		return role.Name
	}
	return tenant.Roles[roleID].Name
}
