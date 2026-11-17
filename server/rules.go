package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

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
	latchkeyv1connect.DomainServiceListKindsProcedure:      anyCaller,
	latchkeyv1connect.DomainServiceRetireKindProcedure:     operator,
	latchkeyv1connect.DomainServiceRestoreKindProcedure:    operator,
	latchkeyv1connect.TenantServiceEnsureTenantProcedure:   operatorOrOwner,

	latchkeyv1connect.AuthorizationServiceCheckProcedure:         ownerOrSelfCheck,
	latchkeyv1connect.AuthorizationServiceCheckBatchProcedure:    ownerOrSelfCheck,
	latchkeyv1connect.AuthorizationServiceExplainAccessProcedure: adminOrSelfExplain,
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

// isSelf reports whether a request names the caller in the caller's own
// tenant, and the caller is one a check would evaluate there. A deactivated
// subject may no longer ask about its access, even with a token that has not
// expired yet.
func isSelf(s *Server, c call, tenant string, subject *latchkeyv1.Subject) bool {
	named, err := subjectOf(subject)
	return err == nil && c.caller.Tenant != "" && c.caller.Tenant == tenant && c.caller.Subject == named &&
		s.snap.Current().Admits(tenant, named)
}

// ownerOrSelfCheck allows a domain owner any check, and anyone else checks
// on themselves only, every one of them in a batch.
func ownerOrSelfCheck(s *Server, c call) bool {
	if isOwner(s, c) {
		return true
	}
	switch req := c.msg.(type) {
	case *latchkeyv1.CheckRequest:
		return isSelf(s, c, req.GetTenant(), req.GetSubject())
	case *latchkeyv1.CheckBatchRequest:
		for _, check := range req.GetChecks() {
			if !isSelf(s, c, check.GetTenant(), check.GetSubject()) {
				return false
			}
		}
		return len(req.GetChecks()) > 0
	}
	return false
}

// adminOrSelfExplain allows anyone to explain their own access, and a
// tenant Admin to explain anyone's in their tenant.
func adminOrSelfExplain(s *Server, c call) bool {
	req, ok := c.msg.(*latchkeyv1.ExplainAccessRequest)
	if !ok {
		return false
	}
	if isSelf(s, c, req.GetTenant(), req.GetSubject()) {
		return true
	}
	return c.caller.Tenant != "" && c.caller.Tenant == req.GetTenant() &&
		s.snap.Current().IsAdmin(req.GetTenant(), c.caller.Subject)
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
