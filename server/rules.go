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

// rules is the one place that says who may call what. An RPC missing from it
// is denied.
var rules = map[string]rule{
	latchkeyv1connect.DomainServiceRegisterDomainProcedure: ownsRequestedDomain,
	latchkeyv1connect.DomainServiceListDomainsProcedure:    anyCaller,
	latchkeyv1connect.DomainServiceListKindsProcedure:      anyCaller,
	latchkeyv1connect.DomainServiceRetireKindProcedure:     operator,
	latchkeyv1connect.DomainServiceRestoreKindProcedure:    operator,
	latchkeyv1connect.TenantServiceEnsureTenantProcedure:   operatorOrOwner,

	latchkeyv1connect.RoleServiceListRolesProcedure:  tenantAdmin,
	latchkeyv1connect.RoleServiceGetRoleProcedure:    tenantAdmin,
	latchkeyv1connect.RoleServiceCreateRoleProcedure: tenantAdmin,
	latchkeyv1connect.RoleServiceUpdateRoleProcedure: tenantAdmin,
	latchkeyv1connect.RoleServiceDeleteRoleProcedure: tenantAdmin,

	latchkeyv1connect.SubjectServiceAddSubjectProcedure:       tenantAdmin,
	latchkeyv1connect.SubjectServiceGetSubjectProcedure:       tenantAdmin,
	latchkeyv1connect.SubjectServiceListSubjectsProcedure:     tenantAdmin,
	latchkeyv1connect.SubjectServiceSetSubjectActiveProcedure: tenantAdmin,

	latchkeyv1connect.GroupServiceCreateGroupProcedure:   tenantAdmin,
	latchkeyv1connect.GroupServiceUpdateGroupProcedure:   tenantAdmin,
	latchkeyv1connect.GroupServiceDeleteGroupProcedure:   tenantAdmin,
	latchkeyv1connect.GroupServiceListGroupsProcedure:    tenantAdmin,
	latchkeyv1connect.GroupServiceAddMembersProcedure:    tenantAdmin,
	latchkeyv1connect.GroupServiceRemoveMembersProcedure: tenantAdmin,
	latchkeyv1connect.GroupServiceListMembersProcedure:   tenantAdmin,

	latchkeyv1connect.BindingServiceCreateBindingProcedure: tenantAdmin,
	latchkeyv1connect.BindingServiceDeleteBindingProcedure: tenantAdmin,
	latchkeyv1connect.BindingServiceListBindingsProcedure:  tenantAdmin,
	latchkeyv1connect.BindingServicePurgeResourceProcedure: ownsPurgedKind,

	latchkeyv1connect.AuthorizationServiceCheckProcedure:         domainOwner,
	latchkeyv1connect.AuthorizationServiceCheckBatchProcedure:    domainOwner,
	latchkeyv1connect.AuthorizationServiceExplainAccessProcedure: tenantAdminOrSelf,

	latchkeyv1connect.DirectoryServiceApplyDirectoryChangesProcedure:        directoryOwner,
	latchkeyv1connect.DirectoryServiceReplaceDirectoryGroupMembersProcedure: directoryOwner,

	latchkeyv1connect.AuditServiceListAuditEntriesProcedure: auditReader,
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

// ownsPurgedKind allows the configured owner of the domain whose kind a
// PurgeResource request names, so a product purges only its own kinds.
func ownsPurgedKind(s *Server, c call) bool {
	req, ok := c.msg.(*latchkeyv1.PurgeResourceRequest)
	if !ok || c.caller.Tenant != "" {
		return false
	}
	domain, _, found := strings.Cut(req.GetKind(), ".")
	if !found {
		return false
	}
	owner, claimed := s.authority.Owners[domain]
	return claimed && owner == c.caller.Subject
}

// domainOwner allows the owner of any domain. A domain owner's rights cover
// every tenant on the instance.
func domainOwner(s *Server, c call) bool {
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

// operatorOrOwner allows an operator or the owner of any domain.
func operatorOrOwner(s *Server, c call) bool {
	return domainOwner(s, c) || operator(s, c)
}

// directoryOwner allows the service in LATCHKEY_DIRECTORY_OWNER, for any
// tenant. With none configured it allows nobody.
func directoryOwner(s *Server, c call) bool {
	owner := s.authority.DirectoryOwner
	return c.caller.Tenant == "" && owner != nil && *owner == c.caller.Subject
}

// tenantAdmin allows an Admin of the tenant the request names, calling from
// inside that tenant. Instance-level callers are never tenant Admins.
func tenantAdmin(s *Server, c call) bool {
	req, ok := c.msg.(interface{ GetTenant() string })
	if !ok || c.caller.Tenant == "" || c.caller.Tenant != req.GetTenant() {
		return false
	}
	return s.snap.Current().IsAdmin(c.caller.Tenant, c.caller.Subject)
}

// tenantAdminOrSelf allows a tenant's Admin to ask about any subject in it,
// and any active subject of the tenant to ask about itself, calling from
// inside the tenant either way.
func tenantAdminOrSelf(s *Server, c call) bool {
	req, ok := c.msg.(*latchkeyv1.ExplainAccessRequest)
	if !ok || c.caller.Tenant == "" || c.caller.Tenant != req.GetTenant() {
		return false
	}
	if tenantAdmin(s, c) {
		return true
	}
	subject, err := subjectOf(req.GetSubject())
	return err == nil && subject == c.caller.Subject && s.snap.Current().IsActive(c.caller.Tenant, c.caller.Subject)
}

// auditReader allows a tenant's Admin to read the tenant's audit log, and
// an operator to read the instance-level log, which a request asks for by
// naming no tenant. An operator does not read a tenant's log.
func auditReader(s *Server, c call) bool {
	req, ok := c.msg.(*latchkeyv1.ListAuditEntriesRequest)
	if !ok {
		return false
	}
	if req.GetTenant() == "" {
		return operator(s, c)
	}
	return tenantAdmin(s, c)
}

// authenticate is the request gate. It runs once the headers arrive and
// before the message is read, so an unauthenticated caller costs no decoding.
// It puts the caller in the context for the guard.
func (s *Server) authenticate(ctx context.Context, spec connect.Spec, _ connect.Peer, header http.Header) (context.Context, error) {
	caller, err := s.auth.Authenticate(ctx, header)
	if err != nil {
		// The reason stays in the log: it can name the issuer expected.
		slog.InfoContext(ctx, "request unauthenticated", "procedure", spec.Procedure, "error", err)
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("unauthenticated"))
	}
	return context.WithValue(ctx, callerKey{}, caller), nil
}

// guard is the interceptor in front of every handler. It applies the RPC's
// rule to the caller the gate authenticated. A request with no caller is
// refused, so a handler mounted without the gate still fails closed.
type guard struct{ s *Server }

func (g guard) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		caller, ok := ctx.Value(callerKey{}).(identity.Caller)
		if !ok {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("unauthenticated"))
		}
		procedure := req.Spec().Procedure
		allowed, ok := rules[procedure]
		if !ok || !allowed(g.s, call{caller: caller, msg: req.Any()}) {
			return nil, connect.NewError(connect.CodePermissionDenied,
				fmt.Errorf("%s may not call %s", caller.Subject, procedure))
		}
		return next(ctx, req)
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
	return datastore.Actor{ID: caller.Subject.String()}
}
