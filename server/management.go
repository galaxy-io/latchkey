package server

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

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

// writeAsAdmin is readAsAdmin for a write. Staff acting as the caller never
// get here: the guard refuses every write they make (rules.go). Once the
// write commits, this replica's snapshot catches up to it, so a check sent
// here next sees it.
//
// A caller who is not an Admin is refused by a read first, so their writes
// never take the tenant's lock that real writes and just-in-time saves wait
// on. The check inside the write is still the one that counts: it catches an
// Admin revoked between the two.
func (s *Server) writeAsAdmin(ctx context.Context, tenant string, fn func(datastore.TenantTx) error) (uint64, error) {
	caller := callerOf(ctx)
	if _, err := s.readAsAdmin(ctx, tenant, func(datastore.TenantReadTx) error { return nil }); err != nil {
		return 0, err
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
