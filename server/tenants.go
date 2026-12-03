package server

import (
	"context"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/engine"
)

// tenantService implements TenantService.
type tenantService struct{ *Server }

var _ latchkeyv1connect.TenantServiceHandler = tenantService{}

// EnsureTenant provisions a tenant. For a tenant that exists, an operator's
// first_admin is bound when the tenant has no Admin, which is the one way to
// give it one again. A domain owner's call never binds on a tenant that
// exists.
func (t tenantService) EnsureTenant(ctx context.Context, req *connect.Request[latchkeyv1.EnsureTenantRequest]) (*connect.Response[latchkeyv1.EnsureTenantResponse], error) {
	var firstAdmin *engine.Subject
	if req.Msg.GetFirstAdmin() != nil {
		admin, err := subjectOf(req.Msg.GetFirstAdmin())
		if err != nil {
			return nil, invalid(err)
		}
		firstAdmin = &admin
	}
	tenant := req.Msg.GetTenant()
	created, rev, err := t.store.EnsureTenant(ctx, tenant, firstAdmin, actor(ctx))
	if err != nil {
		return nil, apiError(ctx, err)
	}
	bound := created && firstAdmin != nil
	if !created && firstAdmin != nil && operator(t.Server, call{caller: callerOf(ctx)}) {
		if bound, rev, err = t.store.EnsureAdmin(ctx, tenant, *firstAdmin, actor(ctx)); err != nil {
			return nil, apiError(ctx, err)
		}
	}
	t.reloadTenant(ctx, tenant, rev)
	return connect.NewResponse(&latchkeyv1.EnsureTenantResponse{Created: created, Revision: rev, AdminBound: bound}), nil
}
