package server

import (
	"context"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/identity"
)

// Local calls the API in process as one caller, for a product that embeds
// Latchkey. Each method applies its RPC's rule to the caller before the
// handler runs, as a mounted call does. Local skips authentication and the
// request size limit, which only matter on the wire. Its methods match the generated clients', so a Local is the
// SDK's Authorizer, Purger and DomainRegistrar.
type Local struct {
	s      *Server
	caller identity.Caller
}

// Local returns the API as caller sees it.
func (s *Server) Local(caller identity.Caller) Local { return Local{s: s, caller: caller} }

// local runs handler for procedure as l's caller, once the rule allows it.
func local[Req, Res any](
	ctx context.Context, l Local, procedure string,
	handler func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error),
	req *connect.Request[Req],
) (*connect.Response[Res], error) {
	if err := l.s.admit(procedure, call{caller: l.caller, msg: req.Any()}); err != nil {
		l.s.metrics.failed(ctx, procedure, l.caller, err)
		return nil, err
	}
	resp, err := handler(context.WithValue(ctx, callerKey{}, l.caller), req)
	l.s.metrics.failed(ctx, procedure, l.caller, err)
	return resp, err
}

// CheckBatch is AuthorizationService.CheckBatch.
func (l Local) CheckBatch(ctx context.Context, req *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error) {
	return local(ctx, l, latchkeyv1connect.AuthorizationServiceCheckBatchProcedure, authorizationService{l.s}.CheckBatch, req)
}

// PurgeResource is BindingService.PurgeResource.
func (l Local) PurgeResource(ctx context.Context, req *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error) {
	return local(ctx, l, latchkeyv1connect.BindingServicePurgeResourceProcedure, bindingService{l.s}.PurgeResource, req)
}

// RegisterDomain is DomainService.RegisterDomain.
func (l Local) RegisterDomain(ctx context.Context, req *connect.Request[latchkeyv1.RegisterDomainRequest]) (*connect.Response[latchkeyv1.RegisterDomainResponse], error) {
	return local(ctx, l, latchkeyv1connect.DomainServiceRegisterDomainProcedure, domainService{l.s}.RegisterDomain, req)
}

// EnsureTenant is TenantService.EnsureTenant.
func (l Local) EnsureTenant(ctx context.Context, req *connect.Request[latchkeyv1.EnsureTenantRequest]) (*connect.Response[latchkeyv1.EnsureTenantResponse], error) {
	return local(ctx, l, latchkeyv1connect.TenantServiceEnsureTenantProcedure, tenantService{l.s}.EnsureTenant, req)
}

// CreateRole is RoleService.CreateRole.
func (l Local) CreateRole(ctx context.Context, req *connect.Request[latchkeyv1.CreateRoleRequest]) (*connect.Response[latchkeyv1.CreateRoleResponse], error) {
	return local(ctx, l, latchkeyv1connect.RoleServiceCreateRoleProcedure, roleService{l.s}.CreateRole, req)
}

// CreateBinding is BindingService.CreateBinding.
func (l Local) CreateBinding(ctx context.Context, req *connect.Request[latchkeyv1.CreateBindingRequest]) (*connect.Response[latchkeyv1.CreateBindingResponse], error) {
	return local(ctx, l, latchkeyv1connect.BindingServiceCreateBindingProcedure, bindingService{l.s}.CreateBinding, req)
}

// DeleteBinding is BindingService.DeleteBinding.
func (l Local) DeleteBinding(ctx context.Context, req *connect.Request[latchkeyv1.DeleteBindingRequest]) (*connect.Response[latchkeyv1.DeleteBindingResponse], error) {
	return local(ctx, l, latchkeyv1connect.BindingServiceDeleteBindingProcedure, bindingService{l.s}.DeleteBinding, req)
}

// AddSubject is SubjectService.AddSubject.
func (l Local) AddSubject(ctx context.Context, req *connect.Request[latchkeyv1.AddSubjectRequest]) (*connect.Response[latchkeyv1.AddSubjectResponse], error) {
	return local(ctx, l, latchkeyv1connect.SubjectServiceAddSubjectProcedure, subjectService{l.s}.AddSubject, req)
}
