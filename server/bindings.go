package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// bindingService implements BindingService. Its Admin RPCs follow
// management.go. PurgeResource is a product's, for the domain owner of the
// purged kind, whom ownsPurgedKind lets through.
type bindingService struct{ *Server }

var _ latchkeyv1connect.BindingServiceHandler = bindingService{}

func (b bindingService) ListBindings(ctx context.Context, req *connect.Request[latchkeyv1.ListBindingsRequest]) (*connect.Response[latchkeyv1.ListBindingsResponse], error) {
	page, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, err
	}
	filter, err := bindingFilter(req.Msg)
	if err != nil {
		return nil, err
	}
	var (
		bindings []datastore.Binding
		total    int
	)
	rev, err := b.readAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantReadTx) error {
		bindings, total, err = tx.ListBindings(ctx, filter, page)
		return err
	})
	if err != nil {
		return nil, err
	}
	resp := &latchkeyv1.ListBindingsResponse{Pagination: pageResponse(page, len(bindings), total), Revision: rev}
	for _, binding := range bindings {
		resp.Bindings = append(resp.Bindings, storedBinding(binding))
	}
	return connect.NewResponse(resp), nil
}

func (b bindingService) CreateBinding(ctx context.Context, req *connect.Request[latchkeyv1.CreateBindingRequest]) (*connect.Response[latchkeyv1.CreateBindingResponse], error) {
	spec := datastore.BindingSpec{Role: req.Msg.GetRole()}
	var err error
	if spec.MemberType, spec.MemberID, err = memberOf(req.Msg.GetMember()); err != nil {
		return nil, err
	}
	if spec.Kind, spec.ResourceID, err = scopeOf(req.Msg.GetScope()); err != nil {
		return nil, err
	}
	var binding datastore.Binding
	rev, err := b.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		binding, err = tx.CreateBinding(ctx, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.CreateBindingResponse{Binding: storedBinding(binding), Revision: rev}), nil
}

func (b bindingService) DeleteBinding(ctx context.Context, req *connect.Request[latchkeyv1.DeleteBindingRequest]) (*connect.Response[latchkeyv1.DeleteBindingResponse], error) {
	rev, err := b.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.DeleteBinding(ctx, req.Msg.GetBindingId())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.DeleteBindingResponse{Revision: rev}), nil
}

// PurgeResource deletes a deleted resource's bindings. The caller is the
// owning product, not a tenant subject, so no Admin is needed, and a tenant
// that never had an Admin can be purged. The rule checked ownership against
// this replica's LATCHKEY_DOMAINS; the store checks it again against the
// owner the database records, inside the write, since a purge cannot be
// undone and replicas roll out a new owner one at a time.
func (b bindingService) PurgeResource(ctx context.Context, req *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error) {
	if req.Msg.GetResourceId() == "" {
		return nil, invalid(errors.New("purge needs a resource id"))
	}
	tenant := req.Msg.GetTenant()
	var purged int
	rev, err := b.store.WriteTenant(ctx, tenant, actor(ctx), func(tx datastore.TenantTx) error {
		var err error
		purged, err = tx.PurgeResource(ctx, callerOf(ctx).Subject, req.Msg.GetKind(), req.Msg.GetResourceId())
		return err
	})
	if err != nil {
		return nil, apiError(ctx, err)
	}
	if purged == 0 {
		return connect.NewResponse(&latchkeyv1.PurgeResourceResponse{}), nil
	}
	b.reloadTenant(ctx, tenant, rev)
	return connect.NewResponse(&latchkeyv1.PurgeResourceResponse{Revision: rev}), nil
}

// bindingFilter reads ListBindings' optional filters.
func bindingFilter(req *latchkeyv1.ListBindingsRequest) (datastore.BindingFilter, error) {
	f := datastore.BindingFilter{Role: req.GetRole()}
	var err error
	if req.GetMember() != nil {
		if f.MemberType, f.MemberID, err = memberOf(req.GetMember()); err != nil {
			return datastore.BindingFilter{}, err
		}
	}
	if req.GetScope() != nil {
		if f.Kind, f.ResourceID, err = scopeOf(req.GetScope()); err != nil {
			return datastore.BindingFilter{}, err
		}
		f.TenantScope = f.Kind == ""
	}
	return f, nil
}

// memberOf reads a binding's member: a subject or a group id.
func memberOf(m *latchkeyv1.Member) (engine.MemberType, string, error) {
	switch member := m.GetMember().(type) {
	case *latchkeyv1.Member_GroupId:
		if member.GroupId == "" {
			return "", "", invalid(errors.New("member needs a group id"))
		}
		return engine.MemberGroup, member.GroupId, nil
	case *latchkeyv1.Member_Subject:
		s, err := subjectOf(member.Subject)
		if err != nil {
			return "", "", invalid(err)
		}
		if s.Type == engine.Service {
			return engine.MemberService, s.ID, nil
		}
		return engine.MemberUser, s.ID, nil
	}
	return "", "", invalid(errors.New("member needs a subject or a group id"))
}

// scopeOf reads a scope: the tenant, as empty kind and resource, or one
// resource, with both set.
func scopeOf(s *latchkeyv1.Scope) (kind, resourceID string, err error) {
	switch scope := s.GetScope().(type) {
	case *latchkeyv1.Scope_Tenant:
		return "", "", nil
	case *latchkeyv1.Scope_Resource:
		if scope.Resource.GetKind() == "" || scope.Resource.GetId() == "" {
			return "", "", invalid(errors.New("a resource scope needs a kind and an id"))
		}
		return scope.Resource.GetKind(), scope.Resource.GetId(), nil
	}
	return "", "", invalid(errors.New("scope needs the tenant or a resource"))
}

// storedBinding is a stored binding as the API shows it.
func storedBinding(b datastore.Binding) *latchkeyv1.Binding {
	pb := protoBinding(b.Binding, b.Role)
	pb.CreatedBy = b.CreatedBy
	if !b.CreatedAt.IsZero() {
		pb.CreatedAt = timestamppb.New(b.CreatedAt)
	}
	return pb
}
