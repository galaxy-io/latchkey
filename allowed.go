package latchkey

import (
	"context"
	"fmt"
	"slices"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// Check is one thing a product asks about its own caller's access, such as
// whether to enable a Run button.
type Check struct {
	// Kind is one the Registration declares, such as filament.pipeline.
	Kind   string
	Action latchkeyv1.Action
	// ResourceID is required for update, delete, invoke and use, and must be
	// empty for read and create. It may be an id the handler just minted for a
	// resource not saved yet, which only a tenant-wide binding allows.
	ResourceID string
}

// Allowed reports, for each check in order, whether the request's caller may
// take it. A deny is false, not an error.
//
// In off and shadow mode every check is allowed without asking Latchkey,
// since neither mode refuses a request. Nothing is logged, so a gate built on
// Allowed does not show in shadow mode's decision log. Otherwise all checks go to the
// Authorizer in one CheckBatch, so they are answered from one snapshot, and
// none is answered from the decision cache. The revisions they carry still
// make older cached decisions stale, as any request's do.
//
// The checks are validated in every mode, so a mistake shows in development
// too. Errors are Connect errors a handler can return as they are.
//   - InvalidArgument: more than 1,000 checks, a kind the Registration does
//     not declare, an action its kind does not support, a ResourceID missing
//     where it is required or set where it is not, or update, delete, invoke
//     or use on a child kind, which is checked through its parent.
//   - Unauthenticated: no caller, or a subject with no type.
//   - Unavailable: the Authorizer failed, timed out or answered badly.
//
// No checks is no answers and no call.
func (ic *Interceptor) Allowed(ctx context.Context, checks []Check) ([]bool, error) {
	if len(checks) > maxChecks {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: more than %d checks", maxChecks))
	}
	asked := make([]check, len(checks))
	for i, c := range checks {
		if err := ic.validCheck(c); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: check %d: %w", i, err))
		}
		asked[i] = check{kind: c.Kind, action: c.Action, id: c.ResourceID}
	}
	allowed := make([]bool, len(checks))
	if len(checks) == 0 || !ic.mode.enforces() {
		for i := range allowed {
			allowed[i] = true
		}
		return allowed, nil
	}
	tenant, subject, err := ic.callerOf(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := ic.askBatch(ctx, tenant, subject, asked)
	if err != nil {
		return nil, err
	}
	if ic.cache != nil {
		ic.cache.seen(tenant, resp.GetRevision(), resp.GetInstanceRevision())
	}
	for i, r := range resp.GetResults() {
		allowed[i] = r.GetAllowed()
	}
	return allowed, nil
}

// validCheck holds c to the rules NewRegistration holds a requirement to.
func (ic *Interceptor) validCheck(c Check) error {
	k, ok := ic.kinds[c.Kind]
	switch {
	case !ok:
		return fmt.Errorf("kind %q is not registered", c.Kind)
	case !slices.Contains(k.GetActions(), c.Action):
		return fmt.Errorf("kind %s does not support %s", c.Kind, actionName(c.Action))
	case tenantScoped(c.Action) && c.ResourceID != "":
		return fmt.Errorf("%s is checked on the tenant, so it takes no resource id", actionName(c.Action))
	case !tenantScoped(c.Action) && c.ResourceID == "":
		return fmt.Errorf("%s is checked on one resource, so it needs a resource id", actionName(c.Action))
	case !tenantScoped(c.Action) && k.GetParentKind() != "":
		return fmt.Errorf("%s is a child kind, which is checked through its parent %s", c.Kind, k.GetParentKind())
	}
	return nil
}
