package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// domainService implements DomainService: the domains and kinds every
// tenant shares.
type domainService struct{ *Server }

var _ latchkeyv1connect.DomainServiceHandler = domainService{}

func (d domainService) RegisterDomain(ctx context.Context, req *connect.Request[latchkeyv1.RegisterDomainRequest]) (*connect.Response[latchkeyv1.RegisterDomainResponse], error) {
	spec, err := domainSpec(req.Msg)
	if err != nil {
		return nil, invalid(err)
	}
	resp := &latchkeyv1.RegisterDomainResponse{}
	push := func(tx datastore.InstanceTx) error {
		var err error
		if resp.Changed, resp.NewestVersion, err = tx.RegisterDomain(ctx, spec); err != nil {
			return err
		}
		changes, err := tx.Changes()
		if err != nil {
			return err
		}
		for _, c := range changes {
			change := &latchkeyv1.DomainChange{Operation: c.Operation}
			if change.Before, err = auditPayload(c.Before); err != nil {
				return err
			}
			if change.After, err = auditPayload(c.After); err != nil {
				return err
			}
			resp.Changes = append(resp.Changes, change)
		}
		return nil
	}
	if req.Msg.GetValidateOnly() {
		// The push runs and is checked in full, then rolls back.
		_, err := d.store.WriteInstance(ctx, actor(ctx), func(tx datastore.InstanceTx) error {
			if err := push(tx); err != nil {
				return err
			}
			return errValidateOnly
		})
		if !errors.Is(err, errValidateOnly) {
			return nil, apiError(ctx, err)
		}
		return connect.NewResponse(resp), nil
	}
	if resp.InstanceRevision, err = d.writeInstance(ctx, push); err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

// ListDomains reads the store, in name order. Domains decide nothing, so the
// snapshot never holds them.
func (d domainService) ListDomains(ctx context.Context, req *connect.Request[latchkeyv1.ListDomainsRequest]) (*connect.Response[latchkeyv1.ListDomainsResponse], error) {
	p, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, err
	}
	domains, rev, err := d.store.ListDomains(ctx)
	if err != nil {
		return nil, apiError(ctx, err)
	}
	page := slicePage(domains, p)
	resp := &latchkeyv1.ListDomainsResponse{
		Domains:          make([]*latchkeyv1.Domain, len(page)),
		Pagination:       pageResponse(p, len(page), len(domains)),
		InstanceRevision: rev,
	}
	for i, dom := range page {
		resp.Domains[i] = &latchkeyv1.Domain{Name: dom.Name, DisplayName: dom.DisplayName, LogoUrl: dom.LogoURL}
	}
	return connect.NewResponse(resp), nil
}

// ListKinds answers from the snapshot, in name order.
func (d domainService) ListKinds(_ context.Context, req *connect.Request[latchkeyv1.ListKindsRequest]) (*connect.Response[latchkeyv1.ListKindsResponse], error) {
	snap := d.snap.Current()
	kinds := make([]engine.Kind, 0, len(snap.Kinds))
	for _, k := range snap.Kinds {
		if domain := req.Msg.GetDomain(); domain != "" && k.Domain() != domain {
			continue
		}
		if k.Retired && !req.Msg.GetIncludeRetired() {
			continue
		}
		kinds = append(kinds, k)
	}
	slices.SortFunc(kinds, func(a, b engine.Kind) int { return cmp.Compare(a.Name, b.Name) })
	p, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, err
	}
	page := slicePage(kinds, p)
	resp := &latchkeyv1.ListKindsResponse{
		Kinds:            make([]*latchkeyv1.Kind, len(page)),
		Pagination:       pageResponse(p, len(page), len(kinds)),
		InstanceRevision: snap.InstanceRevision,
	}
	for i, k := range page {
		resp.Kinds[i] = protoKind(k)
	}
	return connect.NewResponse(resp), nil
}

func (d domainService) RetireKind(ctx context.Context, req *connect.Request[latchkeyv1.RetireKindRequest]) (*connect.Response[latchkeyv1.RetireKindResponse], error) {
	rev, err := d.writeInstance(ctx, func(tx datastore.InstanceTx) error {
		return tx.RetireKind(ctx, req.Msg.GetKind())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.RetireKindResponse{InstanceRevision: rev}), nil
}

func (d domainService) RestoreKind(ctx context.Context, req *connect.Request[latchkeyv1.RestoreKindRequest]) (*connect.Response[latchkeyv1.RestoreKindResponse], error) {
	rev, err := d.writeInstance(ctx, func(tx datastore.InstanceTx) error {
		return tx.RestoreKind(ctx, req.Msg.GetKind())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.RestoreKindResponse{InstanceRevision: rev}), nil
}

// writeInstance runs one write to the shared domains and kinds as the
// caller, then brings the snapshot up to it. Its error is ready to return.
func (d domainService) writeInstance(ctx context.Context, fn func(datastore.InstanceTx) error) (uint64, error) {
	rev, err := d.store.WriteInstance(ctx, actor(ctx), fn)
	if err != nil {
		return 0, apiError(ctx, err)
	}
	d.reloadKinds(ctx, rev)
	return rev, nil
}

// errValidateOnly rolls back a validate_only push once it has been checked.
var errValidateOnly = errors.New("validate only")

// domainSpec reads a push. The store checks names, parents and versions.
func domainSpec(req *latchkeyv1.RegisterDomainRequest) (datastore.DomainSpec, error) {
	spec := datastore.DomainSpec{
		Name:           req.GetDomain(),
		Version:        req.GetVersion(),
		Kinds:          make([]engine.Kind, len(req.GetKinds())),
		RetiredKinds:   req.GetRetiredKinds(),
		RetiredActions: make(map[string][]engine.Action, len(req.GetRetiredActions())),
		DisplayName:    req.GetDisplayName(),
		LogoURL:        req.GetLogoUrl(),
	}
	for i, k := range req.GetKinds() {
		actions, err := actionsOf(k.GetActions())
		if err != nil {
			return datastore.DomainSpec{}, fmt.Errorf("kind %q: %w", k.GetName(), err)
		}
		spec.Kinds[i] = engine.Kind{
			Name:           k.GetName(),
			Actions:        actions,
			AdminOnly:      k.GetAdminOnly(),
			ResourceScoped: k.GetResourceScoped(),
			ParentKind:     k.GetParentKind(),
			DisplayName:    k.GetDisplayName(),
		}
	}
	for kind, list := range req.GetRetiredActions() {
		actions, err := actionsOf(list.GetActions())
		if err != nil {
			return datastore.DomainSpec{}, fmt.Errorf("retired actions of %q: %w", kind, err)
		}
		spec.RetiredActions[kind] = actions
	}
	return spec, nil
}
