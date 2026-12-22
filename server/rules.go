package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

// call is one authenticated request, as a rule sees it.
type call struct {
	caller identity.Caller
	msg    any // the request message
}

// A rule reports whether the caller may make the call. Rules read
// configuration and the snapshot, never the database.
type rule func(s *Server, c call) bool

// access is an RPC's rule, and whether the RPC only reads. Every entry in
// rules says which, so a new RPC cannot be left unclassified. A caller acting
// as someone else, staff impersonating a user or a product, may make read
// calls only, as security.mdx's impersonation rule says. The guard refuses
// their writes before the rule runs, and is the one place that does: no
// handler checks again. So an RPC marked reads must change nothing for such
// a caller, not even as a side effect; Check and CheckBatch save a new user
// only for a caller acting as themselves.
type access struct {
	rule  rule
	reads bool
}

// reads marks an RPC that changes nothing, which an impersonated caller may
// make when r allows it.
func reads(r rule) access { return access{rule: r, reads: true} }

// writes marks an RPC that changes something, which an impersonated caller
// may never make.
func writes(r rule) access { return access{rule: r} }

// errImpersonatedWrite is refused to a caller acting as someone else.
var errImpersonatedWrite = errors.New("writes are not allowed while acting as someone else")

// admit reports whether the caller may make a call to procedure, as a
// PermissionDenied error when it may not.
func (s *Server) admit(procedure string, c call) error {
	a, ok := rules[procedure]
	switch {
	case !ok:
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("%s may not call %s", c.caller.Subject, procedure))
	case c.caller.Impersonator != "" && !a.reads:
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("%s as %s: %w", c.caller.Impersonator, c.caller.Subject, errImpersonatedWrite))
	case !a.rule(s, c):
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("%s may not call %s", c.caller.Subject, procedure))
	}
	return nil
}

// rules is the one place that says who may call what. An RPC missing from it
// is denied.
var rules = map[string]access{
	latchkeyv1connect.DomainServiceRegisterDomainProcedure: writes(ownsRequestedDomain),
	latchkeyv1connect.DomainServiceListDomainsProcedure:    reads(anyCaller),
	latchkeyv1connect.DomainServiceListKindsProcedure:      reads(anyCaller),
	latchkeyv1connect.DomainServiceRetireKindProcedure:     writes(operator),
	latchkeyv1connect.DomainServiceRestoreKindProcedure:    writes(operator),
	latchkeyv1connect.TenantServiceEnsureTenantProcedure:   writes(operatorOrOwner),

	latchkeyv1connect.AuthorizationServiceCheckProcedure:         reads(ownerOrSelfCheck),
	latchkeyv1connect.AuthorizationServiceCheckBatchProcedure:    reads(ownerOrSelfCheck),
	latchkeyv1connect.AuthorizationServiceExplainAccessProcedure: reads(adminOrSelfExplain),

	// The management API. inTenant only matches identities. Its handlers
	// require an Admin, in the request's own transaction (management.go).
	latchkeyv1connect.RoleServiceListRolesProcedure:  reads(inTenant),
	latchkeyv1connect.RoleServiceGetRoleProcedure:    reads(inTenant),
	latchkeyv1connect.RoleServiceCreateRoleProcedure: writes(inTenant),
	latchkeyv1connect.RoleServiceUpdateRoleProcedure: writes(inTenant),
	latchkeyv1connect.RoleServiceDeleteRoleProcedure: writes(inTenant),

	latchkeyv1connect.BindingServiceListBindingsProcedure:  reads(inTenant),
	latchkeyv1connect.BindingServiceCreateBindingProcedure: writes(inTenant),
	latchkeyv1connect.BindingServiceDeleteBindingProcedure: writes(inTenant),
	latchkeyv1connect.BindingServicePurgeResourceProcedure: writes(ownsPurgedKind),

	latchkeyv1connect.GroupServiceListGroupsProcedure:    reads(inTenant),
	latchkeyv1connect.GroupServiceCreateGroupProcedure:   writes(inTenant),
	latchkeyv1connect.GroupServiceUpdateGroupProcedure:   writes(inTenant),
	latchkeyv1connect.GroupServiceDeleteGroupProcedure:   writes(inTenant),
	latchkeyv1connect.GroupServiceListMembersProcedure:   reads(inTenant),
	latchkeyv1connect.GroupServiceAddMembersProcedure:    writes(inTenant),
	latchkeyv1connect.GroupServiceRemoveMembersProcedure: writes(inTenant),

	latchkeyv1connect.SubjectServiceListSubjectsProcedure:     reads(inTenant),
	latchkeyv1connect.SubjectServiceGetSubjectProcedure:       reads(inTenant),
	latchkeyv1connect.SubjectServiceAddSubjectProcedure:       writes(inTenant),
	latchkeyv1connect.SubjectServiceSetSubjectActiveProcedure: writes(inTenant),
	latchkeyv1connect.SubjectServiceUpdateSubjectProcedure:    writes(inTenant),

	latchkeyv1connect.AuditServiceListAuditEntriesProcedure: reads(auditReader),

	latchkeyv1connect.DirectoryServiceApplyDirectoryChangesProcedure:        writes(directoryOwner),
	latchkeyv1connect.DirectoryServiceReplaceDirectoryGroupMembersProcedure: writes(directoryOwner),
}

// auditReader allows a tenant's log to a caller inside that tenant, whom
// the handler then requires to be its Admin, and the instance's log, which
// a request asks for by naming no tenant, to an operator. An operator does
// not read a tenant's log, nor a tenant's Admin the instance's.
func auditReader(s *Server, c call) bool {
	req, ok := c.msg.(*latchkeyv1.ListAuditEntriesRequest)
	if !ok {
		return false
	}
	if req.GetTenant() == "" {
		return operator(s, c)
	}
	return inTenant(s, c)
}

// inTenant allows a caller acting from inside the tenant its request names.
// Instance-level callers, which belong to no tenant, never match.
func inTenant(_ *Server, c call) bool {
	req, ok := c.msg.(interface{ GetTenant() string })
	return ok && c.caller.Tenant != "" && c.caller.Tenant == req.GetTenant()
}

// ownsPurgedKind allows the owner of the domain whose kind a PurgeResource
// names, calling as itself rather than from inside a tenant, so a product
// purges bindings on its own kinds only.
func ownsPurgedKind(s *Server, c call) bool {
	req, ok := c.msg.(*latchkeyv1.PurgeResourceRequest)
	if !ok || !isOwner(s, c) {
		return false
	}
	domain, typ, found := strings.Cut(req.GetKind(), ".")
	owner, claimed := s.authority.Owners[domain]
	return found && typ != "" && claimed && owner == c.caller.Subject
}

// anyCaller allows every authenticated caller.
func anyCaller(*Server, call) bool { return true }

// Instance rights belong to services outside any tenant. A caller in a
// tenant never holds them, even with the same id as a configured service.

// operator allows the operators in LATCHKEY_OPERATORS.
func operator(s *Server, c call) bool {
	return c.caller.Tenant == "" && slices.Contains(s.authority.Operators, c.caller.Subject)
}

// ownsRequestedDomain allows the configured owner of the domain a
// RegisterDomain request names. An unclaimed domain has no owner, so nobody
// may register it.
func ownsRequestedDomain(s *Server, c call) bool {
	req, ok := c.msg.(*latchkeyv1.RegisterDomainRequest)
	if !ok || c.caller.Tenant != "" {
		return false
	}
	owner, claimed := s.authority.Owners[req.GetDomain()]
	return claimed && owner == c.caller.Subject
}

// directoryOwner allows the one service in LATCHKEY_DIRECTORY_OWNER. With
// none configured, nobody may call DirectoryService.
func directoryOwner(s *Server, c call) bool {
	owner := s.authority.DirectoryOwner
	return c.caller.Tenant == "" && owner != (engine.Subject{}) && c.caller.Subject == owner
}

// operatorOrOwner allows an operator or the owner of any domain.
func operatorOrOwner(s *Server, c call) bool {
	return isOwner(s, c) || operator(s, c)
}

// isOwner reports whether the caller owns any domain. Products check on
// behalf of their users, in any tenant.
func isOwner(s *Server, c call) bool {
	if c.caller.Tenant != "" {
		return false
	}
	for _, owner := range s.authority.Owners {
		if owner == c.caller.Subject {
			return true
		}
	}
	return false
}

// AuthorizationService is guarded in two halves. The rules below match
// identities only: who may ask about whom. What the caller's state allows is
// checked by the handler with mayAsk: whether a caller asking about itself is
// still active, against the snapshot that answers, so the permission and the
// decision come from the same policy; and whether a caller asking about
// someone else is still an Admin, against the database, as the management
// API checks it.

// isSelf reports whether a request names the caller, in the caller's own
// tenant.
func isSelf(c call, tenant string, subject *latchkeyv1.Subject) bool {
	named, err := subjectOf(subject)
	return err == nil && c.caller.Tenant != "" && c.caller.Tenant == tenant && c.caller.Subject == named
}

// ownerOrSelfCheck allows a domain owner any check, and anyone else checks
// on themselves only, every one of them in a batch.
func ownerOrSelfCheck(s *Server, c call) bool {
	if isOwner(s, c) {
		return true
	}
	switch req := c.msg.(type) {
	case *latchkeyv1.CheckRequest:
		return isSelf(c, req.GetTenant(), req.GetSubject())
	case *latchkeyv1.CheckBatchRequest:
		for _, check := range req.GetChecks() {
			if !isSelf(c, check.GetTenant(), check.GetSubject()) {
				return false
			}
		}
		return len(req.GetChecks()) > 0
	}
	return false
}

// adminOrSelfExplain allows a caller to explain anyone in its own tenant.
// mayAsk then requires an Admin, read from the database, for anyone but
// itself.
func adminOrSelfExplain(_ *Server, c call) bool {
	req, ok := c.msg.(*latchkeyv1.ExplainAccessRequest)
	return ok && c.caller.Tenant != "" && c.caller.Tenant == req.GetTenant()
}

// mayAsk is the handler's half of the guard. A domain owner may ask about
// anyone. Anyone else asking about themselves must be admitted in snap, the
// snapshot about to answer: known and active or a first-time user, so a
// deactivated subject whose token has not expired yet is refused. In a
// tenant snap does not hold, the engine answers instead, with its
// not-provisioned deny. To ask
// about someone else, the caller must be the tenant's Admin, read from the
// database as the management API reads it, not from snap. So an Admin
// revoked through another replica learns nothing more about other subjects,
// and a user who became an Admin by joining Everyone counts at once.
func (s *Server) mayAsk(ctx context.Context, snap *engine.Snapshot, tenant string, about engine.Subject) error {
	caller := callerOf(ctx)
	_, held := snap.Tenants[tenant]
	switch {
	case isOwner(s, call{caller: caller}):
		return nil
	case caller.Subject == about && (!held || snap.Admits(tenant, about)):
		return nil
	case caller.Subject != about:
		if _, err := s.store.ReadTenant(ctx, tenant, func(tx datastore.TenantReadTx) error {
			return requireAdmin(ctx, tx, caller)
		}); err == nil {
			return nil
		} else if !errors.Is(err, errNotAdmin) && !errors.Is(err, datastore.ErrTenantNotProvisioned) {
			return unavailable(ctx, err)
		}
	}
	return connect.NewError(connect.CodePermissionDenied,
		fmt.Errorf("%s may not ask about %s in %s", caller.Subject, about, tenant))
}

// unavailable is the error for a database read a check-path RPC could not
// make: Unavailable, which the caller may retry, as snapshotFor answers
// when it cannot reach the database. A cancelled or expired request keeps
// its own code.
func unavailable(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err() // Connect maps it to Canceled or DeadlineExceeded
	}
	slog.WarnContext(ctx, "reading the database for a check failed", "procedure", procedureOf(ctx), "error", err)
	return connect.NewError(connect.CodeUnavailable, errors.New("policy could not be read from the database"))
}

// authenticate is the request gate. It runs once the headers arrive and
// before the message is read, so an unauthenticated caller costs no decoding.
// It puts the caller in the context for the guard.
func (s *Server) authenticate(ctx context.Context, spec connect.Spec, _ connect.Peer, header http.Header) (context.Context, error) {
	caller, err := s.auth.Authenticate(identity.WithProcedure(ctx, spec.Procedure), header)
	if err != nil {
		// The reason stays in the log: it can name the issuer expected.
		slog.InfoContext(ctx, "request unauthenticated", "procedure", spec.Procedure, "error", err)
		err = connect.NewError(connect.CodeUnauthenticated, errors.New("unauthenticated"))
		s.metrics.failed(ctx, spec.Procedure, identity.Caller{}, err)
		return nil, err
	}
	return context.WithValue(ctx, callerKey{}, caller), nil
}

// guard is the interceptor in front of every handler. It applies the RPC's
// access to the caller the gate authenticated. A request with no caller is
// refused, so a handler mounted without the gate still fails closed.
type guard struct{ s *Server }

func (g guard) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		caller, ok := ctx.Value(callerKey{}).(identity.Caller)
		if !ok {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("unauthenticated"))
		}
		procedure := req.Spec().Procedure
		if err := g.s.admit(procedure, call{caller: caller, msg: req.Any()}); err != nil {
			g.s.metrics.failed(ctx, procedure, caller, err)
			return nil, err
		}
		resp, err := next(ctx, req)
		g.s.metrics.failed(ctx, procedure, caller, err)
		return resp, err
	}
}

func (guard) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler refuses streams. The API has none, and one added
// later must not run unguarded.
func (guard) WrapStreamingHandler(connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(context.Context, connect.StreamingHandlerConn) error {
		return connect.NewError(connect.CodeUnimplemented, errors.New("streaming is not supported"))
	}
}

type callerKey struct{}

// actor is the request's caller as the audit log records it. The gate put
// the caller in ctx before the handler ran.
func actor(ctx context.Context) datastore.Actor {
	caller, _ := ctx.Value(callerKey{}).(identity.Caller)
	return datastore.Actor{ID: caller.Subject.String(), Impersonator: caller.Impersonator}
}
