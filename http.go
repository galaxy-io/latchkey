package latchkey

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"connectrpc.com/connect"
	"go.opentelemetry.io/otel/attribute"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// HTTP enforces one requirement on a plain HTTP route, such as Alchemy's
// POST /functions/<id>/invoke. idFrom reads the resource id from the
// request and must be nil for read and create. The requirement names its
// kind in full, as Go code does, such as alchemy.function, and takes no
// id_field, resolve_parent, if_set or unless_set. Denials answer 401, 403,
// 400 or 503 as the Connect codes the Interceptor uses.
func (ic *Interceptor) HTTP(req *latchkeyv1.Requirement, idFrom func(*http.Request) string, next http.Handler) (http.Handler, error) {
	if err := ic.checkHTTPRequirement(req, idFrom != nil); err != nil {
		return nil, fmt.Errorf("latchkey HTTP: %w", err)
	}
	if next == nil {
		return nil, errors.New("latchkey HTTP: no handler")
	}
	if ic.mode == ModeOff {
		return next, nil
	}
	kind, action := req.GetKind(), req.GetAction()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		what := r.Method + " " + r.URL.Path
		var attrs []attribute.KeyValue
		if r.Pattern != "" { // the route template, never the ids in the path
			attrs = append(attrs, attribute.String("http.route", r.Pattern))
		}
		ctx, span := tel().span(r.Context(), "authorize", attrs...)
		d, err := ic.decide(ctx, accessRequires, func(string) ([]check, []check, error) {
			c := check{kind: kind, action: action}
			if idFrom != nil {
				if c.id = idFrom(r); c.id == "" {
					return nil, nil, connect.NewError(connect.CodeInvalidArgument, errors.New("latchkey: the resource id is empty"))
				}
			}
			return []check{c}, nil, nil
		})
		endSpan(span, err)
		ic.record(ctx, what, d, err)
		if err != nil && ic.mode.enforces() {
			http.Error(w, err.Error(), httpStatus(err))
			return
		}
		next.ServeHTTP(w, r)
	}), nil
}

// checkHTTPRequirement holds a route's requirement to the rules NewRegistration
// holds an annotation to.
func (ic *Interceptor) checkHTTPRequirement(req *latchkeyv1.Requirement, hasID bool) error {
	switch {
	case req == nil:
		return errors.New("no requirement")
	case unknown(req):
		return errors.New("the requirement has fields this SDK does not know, so upgrade the SDK")
	case req.GetIdField() != "" || req.GetResolveParent() != "" || req.GetIfSet() != "" || req.GetUnlessSet() != "":
		return errors.New("a route's requirement takes no id_field, resolve_parent, if_set or unless_set")
	case !validAction(req.GetAction()):
		return fmt.Errorf("action %v is not in the vocabulary", req.GetAction())
	}
	k, ok := ic.kinds[req.GetKind()]
	switch {
	case !ok:
		return fmt.Errorf("kind %q is not registered", req.GetKind())
	case !slices.Contains(k.GetActions(), req.GetAction()):
		return fmt.Errorf("kind %s does not support %s", k.GetName(), actionName(req.GetAction()))
	case tenantScoped(req.GetAction()) && hasID:
		return fmt.Errorf("%s is checked on the tenant, so it takes no idFrom", actionName(req.GetAction()))
	case !tenantScoped(req.GetAction()) && !hasID:
		return fmt.Errorf("%s is checked on one resource, so it needs idFrom", actionName(req.GetAction()))
	case !tenantScoped(req.GetAction()) && k.GetParentKind() != "":
		return fmt.Errorf("%s is a child kind, which is checked through its parent %s", k.GetName(), k.GetParentKind())
	}
	return nil
}

// httpStatus is the HTTP status for a Connect code the Interceptor returns.
func httpStatus(err error) int {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return http.StatusUnauthorized
	case connect.CodeInvalidArgument:
		return http.StatusBadRequest
	case connect.CodeUnavailable:
		return http.StatusServiceUnavailable
	}
	return http.StatusForbidden
}
