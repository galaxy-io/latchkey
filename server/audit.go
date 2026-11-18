package server

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
)

// auditService implements AuditService. The audit log is read from the
// database, since the snapshot does not hold it.
type auditService struct{ *Server }

var _ latchkeyv1connect.AuditServiceHandler = auditService{}

// ListAuditEntries lists a tenant's entries, or the instance-level entries
// for a request that names no tenant, newest first. With no pagination it
// returns the first page at the default size, never the whole log.
func (a auditService) ListAuditEntries(ctx context.Context, req *connect.Request[latchkeyv1.ListAuditEntriesRequest]) (*connect.Response[latchkeyv1.ListAuditEntriesResponse], error) {
	offset, size, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, invalid(err)
	}
	q := datastore.AuditQuery{Tenant: req.Msg.GetTenant(), Actor: req.Msg.GetActor(), Entity: req.Msg.GetEntity(), Offset: offset, Limit: size}
	if since := req.Msg.GetSince(); since != nil {
		if err := since.CheckValid(); err != nil {
			return nil, invalid(fmt.Errorf("since: %w", err))
		}
		q.Since = since.AsTime()
	}
	entries, total, err := a.store.ListAudit(ctx, q)
	if err != nil {
		return nil, apiError(ctx, err)
	}
	out := make([]*latchkeyv1.AuditEntry, len(entries))
	for i, e := range entries {
		if out[i], err = protoAuditEntry(e); err != nil {
			return nil, apiError(ctx, err)
		}
	}
	return connect.NewResponse(&latchkeyv1.ListAuditEntriesResponse{
		Entries:    out,
		Pagination: pageResponse(min(offset, total), size, total),
	}), nil
}

func protoAuditEntry(e datastore.AuditEntry) (*latchkeyv1.AuditEntry, error) {
	before, err := payload(e.Before)
	if err != nil {
		return nil, fmt.Errorf("audit entry %s before: %w", e.ID, err)
	}
	after, err := payload(e.After)
	if err != nil {
		return nil, fmt.Errorf("audit entry %s after: %w", e.ID, err)
	}
	return &latchkeyv1.AuditEntry{
		Id:           e.ID,
		Tenant:       e.Tenant,
		Revision:     e.Revision,
		Actor:        e.Actor,
		Impersonator: e.Impersonator,
		Operation:    e.Operation,
		Before:       before,
		After:        after,
		CreatedAt:    timestamppb.New(e.CreatedAt),
	}, nil
}

// payload reads a stored JSON object, nil when there is none.
func payload(b []byte) (*structpb.Struct, error) {
	if b == nil {
		return nil, nil
	}
	s := &structpb.Struct{}
	if err := protojson.Unmarshal(b, s); err != nil {
		return nil, err
	}
	return s, nil
}
