package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	if c.caller.Tenant != "" {
		return false
	}
	for _, owner := range s.authority.Owners {
		if owner == c.caller.Subject {
			return true
		}
	}
	return operator(s, c)
}

// guard is the interceptor in front of every handler. It authenticates the
// request, applies the RPC's rule, and hands the caller to the handler.
type guard struct{ s *Server }

func (g guard) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		procedure := req.Spec().Procedure
		caller, err := g.s.auth.Authenticate(ctx, req.Header())
		if err != nil {
			// The reason stays in the log: it can name the issuer expected.
			slog.InfoContext(ctx, "request unauthenticated", "procedure", procedure, "error", err)
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("unauthenticated"))
		}
		allowed, ok := rules[procedure]
		if !ok || !allowed(g.s, call{caller: caller, msg: req.Any()}) {
			return nil, connect.NewError(connect.CodePermissionDenied,
				fmt.Errorf("%s may not call %s", caller.Subject, procedure))
		}
		return next(context.WithValue(ctx, callerKey{}, caller), req)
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

// actor is the request's caller as the audit log records it. The guard put
// the caller in ctx before the handler ran.
func actor(ctx context.Context) datastore.Actor {
	caller, _ := ctx.Value(callerKey{}).(identity.Caller)
	return datastore.Actor{ID: caller.Subject.String()}
}
