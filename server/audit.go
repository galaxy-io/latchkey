package server

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
)

// auditService implements AuditService. The log lives only in the
// database. A tenant's log is read like the rest of the management API: in
// one transaction that also checks the caller is the tenant's Admin
// (management.go). The instance's log, for domains and kinds, is for
// operators, whom auditReader lets through.
type auditService struct{ *Server }

var _ latchkeyv1connect.AuditServiceHandler = auditService{}

// ListAuditEntries lists a tenant's entries, or the instance's for a request
// that names no tenant, newest first.
func (a auditService) ListAuditEntries(ctx context.Context, req *connect.Request[latchkeyv1.ListAuditEntriesRequest]) (*connect.Response[latchkeyv1.ListAuditEntriesResponse], error) {
	page, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, err
	}
	filter := datastore.AuditFilter{Actor: req.Msg.GetActor(), Entity: req.Msg.GetEntity()}
	if since := req.Msg.GetSince(); since != nil {
		if err := since.CheckValid(); err != nil {
			return nil, invalid(fmt.Errorf("since: %w", err))
		}
		filter.Since = since.AsTime()
	}
	var (
		entries []datastore.AuditEntry
		total   int
	)
	if tenant := req.Msg.GetTenant(); tenant != "" {
		_, err = a.readAsAdmin(ctx, tenant, func(tx datastore.TenantReadTx) error {
			entries, total, err = tx.ListAudit(ctx, filter, page)
			return err
		})
	} else {
		// auditReader lets only operators this far. The instance's log spans
		// every domain, so the handler checks again rather than rest on one
		// entry in the rule map.
		if !operator(a.Server, call{caller: callerOf(ctx)}) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("the instance's audit log is for operators"))
		}
		if entries, total, err = a.store.ListInstanceAudit(ctx, filter, page); err != nil {
			err = apiError(ctx, err)
		}
	}
	if err != nil {
		return nil, err
	}
	resp := &latchkeyv1.ListAuditEntriesResponse{Pagination: pageResponse(page, len(entries), total)}
	for _, e := range entries {
		entry, err := protoAuditEntry(e)
		if err != nil {
			return nil, apiError(ctx, err)
		}
		resp.Entries = append(resp.Entries, entry)
	}
	return connect.NewResponse(resp), nil
}

func protoAuditEntry(e datastore.AuditEntry) (*latchkeyv1.AuditEntry, error) {
	before, err := auditPayload(e.Before)
	if err != nil {
		return nil, fmt.Errorf("audit entry %s before: %w", e.ID, err)
	}
	after, err := auditPayload(e.After)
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

// auditPayload reads a stored JSON object, nil when there is none. Only
// the store writes payloads, always as objects, so one that is not an
// object is corruption: the call fails rather than show the entry without
// it. Numbers come back as doubles, exact up to 2^53, which no payload
// field reaches today.
func auditPayload(b []byte) (*structpb.Struct, error) {
	if b == nil {
		return nil, nil
	}
	s := &structpb.Struct{}
	if err := protojson.Unmarshal(b, s); err != nil {
		return nil, err
	}
	return s, nil
}
