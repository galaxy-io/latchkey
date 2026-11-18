package server

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/identity"
)

// The management API is RoleService, BindingService, GroupService and
// SubjectService. Its rule, inTenant, only matches identities: the caller
// acts from inside the tenant the request names. Whether the caller is that
// tenant's Admin is decided here instead, in the same database transaction
// that serves the request, so a grant or revocation counts from the next
// request on, whichever replica wrote it. The snapshot, which can lag a
// write, never decides it.

// errNotAdmin is refused to a caller who is not an Admin of the tenant.
var errNotAdmin = errors.New("only an Admin of the tenant may manage it")

// readAsAdmin runs fn over the request's tenant in one read transaction,
// once the caller is found to be its Admin there. It returns the revision fn
// read at, or an error ready to return.
func (s *Server) readAsAdmin(ctx context.Context, tenant string, fn func(datastore.TenantReadTx) error) (uint64, error) {
	caller := callerOf(ctx)
	rev, err := s.store.ReadTenant(ctx, tenant, func(tx datastore.TenantReadTx) error {
		if err := requireAdmin(ctx, tx, caller); err != nil {
			return err
		}
		return fn(tx)
	})
	if err != nil {
		return 0, managementError(ctx, err)
	}
	return rev, nil
}

// writeAsAdmin is readAsAdmin for a write. Staff acting as the caller may
// not write at all, as security.mdx's impersonation rule says. Once the
// write commits, this replica's snapshot catches up to it, so a check sent
// here next sees it.
func (s *Server) writeAsAdmin(ctx context.Context, tenant string, fn func(datastore.TenantTx) error) (uint64, error) {
	caller := callerOf(ctx)
	if caller.Impersonator != "" {
		return 0, connect.NewError(connect.CodePermissionDenied, errors.New("management writes are not allowed while acting as someone else"))
	}
	rev, err := s.store.WriteTenant(ctx, tenant, actor(ctx), func(tx datastore.TenantTx) error {
		if err := requireAdmin(ctx, tx, caller); err != nil {
			return err
		}
		return fn(tx)
	})
	if err != nil {
		return 0, managementError(ctx, err)
	}
	s.reloadTenant(ctx, tenant, rev)
	return rev, nil
}

func requireAdmin(ctx context.Context, tx datastore.TenantReadTx, caller identity.Caller) error {
	admin, err := tx.IsAdmin(ctx, caller.Subject)
	if err != nil {
		return err
	}
	if !admin {
		return errNotAdmin
	}
	return nil
}

// managementError is apiError, except that a caller who is not an Admin is
// PermissionDenied. A request already refused, such as an invalid one built
// inside fn, passes through unchanged.
func managementError(ctx context.Context, err error) error {
	if errors.Is(err, errNotAdmin) {
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("%s: %w", callerOf(ctx).Subject, errNotAdmin))
	}
	if ce := new(connect.Error); errors.As(err, &ce) {
		return ce
	}
	return apiError(ctx, err)
}

func callerOf(ctx context.Context) identity.Caller {
	caller, _ := ctx.Value(callerKey{}).(identity.Caller)
	return caller
}

// pageOf reads a list request's pagination as a store page. No pagination
// asks for the first maxPageSize items.
func pageOf(p *latchkeyv1.PaginationRequest) (datastore.Page, error) {
	if p == nil {
		return datastore.Page{Limit: maxPageSize}, nil
	}
	offset, err := decodeCursor(p.GetCursor())
	if err != nil {
		return datastore.Page{}, invalid(err)
	}
	size := defaultPageSize
	if n := int(p.GetPageSize()); n > 0 {
		size = min(n, maxPageSize)
	}
	return datastore.Page{Offset: offset, Limit: size}, nil
}

// pageResponse describes the page p of a list with total items, n of them
// on this page.
func pageResponse(p datastore.Page, n, total int) *latchkeyv1.PaginationResponse {
	resp := &latchkeyv1.PaginationResponse{Total: int32(total)} //nolint:gosec // a tenant holds far fewer than 2^31 of anything
	// A cursor past the end gives an empty page, whose previous page is the
	// last full one, not another empty one.
	if p.Offset > 0 {
		resp.PreviousCursor = proto.String(encodeCursor(max(min(p.Offset, total)-p.Limit, 0)))
	}
	if p.Offset+n < total {
		resp.NextCursor = proto.String(encodeCursor(p.Offset + n))
	}
	return resp
}
