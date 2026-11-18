package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/engine"
)

// maxBatch caps the checks in one CheckBatch, as the SDK does.
const maxBatch = 1000

// authorizationService implements AuthorizationService, the hot path. Every
// answer comes from the snapshot, at the revisions the response reports.
type authorizationService struct{ *Server }

var _ latchkeyv1connect.AuthorizationServiceHandler = authorizationService{}

func (a authorizationService) Check(ctx context.Context, req *connect.Request[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
	r, err := checkRequestOf(req.Msg)
	if err != nil {
		return nil, invalid(err)
	}
	snap, caughtUp, err := a.snapshotAt(ctx, r.Tenant, req.Msg.GetMinRevision(), req.Msg.GetMinInstanceRevision())
	if err != nil {
		return nil, err
	}
	if !caughtUp {
		return connect.NewResponse(revisionTimeout(snap, r.Tenant)), nil
	}
	d, err := snap.Check(r)
	if err != nil {
		return nil, checkError(ctx, err)
	}
	a.saveJIT(ctx, r, d)
	return connect.NewResponse(protoDecision(d)), nil
}

// CheckBatch answers every check against one snapshot. The checks must name
// one tenant, since the response reports one tenant revision. The wait is
// for the highest revisions any check asks for, and a check that cannot be
// evaluated fails the whole batch.
func (a authorizationService) CheckBatch(ctx context.Context, req *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error) {
	checks := req.Msg.GetChecks()
	switch {
	case len(checks) == 0:
		return nil, invalid(errors.New("a batch needs at least one check"))
	case len(checks) > maxBatch:
		return nil, invalid(fmt.Errorf("a batch holds at most %d checks, got %d", maxBatch, len(checks)))
	}
	tenant := checks[0].GetTenant()
	reqs := make([]engine.Request, len(checks))
	var minRev, minInstanceRev uint64
	for i, c := range checks {
		if c.GetTenant() != tenant {
			return nil, invalid(fmt.Errorf("check %d names tenant %q; every check in a batch names %q", i, c.GetTenant(), tenant))
		}
		r, err := checkRequestOf(c)
		if err != nil {
			return nil, invalid(fmt.Errorf("check %d: %w", i, err))
		}
		reqs[i] = r
		minRev = max(minRev, c.GetMinRevision())
		minInstanceRev = max(minInstanceRev, c.GetMinInstanceRevision())
	}
	snap, caughtUp, err := a.snapshotAt(ctx, tenant, minRev, minInstanceRev)
	if err != nil {
		return nil, err
	}
	resp := &latchkeyv1.CheckBatchResponse{Results: make([]*latchkeyv1.CheckResponse, len(reqs)), InstanceRevision: snap.InstanceRevision}
	if t, ok := snap.Tenants[tenant]; ok {
		resp.Revision = t.Revision
	}
	if !caughtUp {
		for i := range resp.Results {
			resp.Results[i] = revisionTimeout(snap, tenant)
		}
		return connect.NewResponse(resp), nil
	}
	decisions, _, err := snap.CheckAll(reqs)
	if err != nil {
		return nil, checkError(ctx, err)
	}
	for i, d := range decisions {
		resp.Results[i] = protoDecision(d)
		a.saveJIT(ctx, reqs[i], d)
	}
	return connect.NewResponse(resp), nil
}

// ExplainAccess lists a subject's groups and the bindings that reach it,
// and with a kind and action, the decision for that check.
func (a authorizationService) ExplainAccess(ctx context.Context, req *connect.Request[latchkeyv1.ExplainAccessRequest]) (*connect.Response[latchkeyv1.ExplainAccessResponse], error) {
	subject, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	kind, action := req.Msg.GetKind(), req.Msg.GetAction()
	if (kind == "") != (action == latchkeyv1.Action_ACTION_UNSPECIFIED) {
		return nil, invalid(errors.New("a decision needs both a kind and an action"))
	}
	snap, _, err := a.snapshotAt(ctx, req.Msg.GetTenant(), 0, 0)
	if err != nil {
		return nil, err
	}
	tenant, err := tenantOf(snap, req.Msg.GetTenant())
	if err != nil {
		return nil, err
	}
	e, err := snap.Explain(tenant.ID, subject)
	if err != nil {
		return nil, checkError(ctx, err)
	}
	resp := &latchkeyv1.ExplainAccessResponse{
		SubjectKnown:     e.Known,
		GroupIds:         e.GroupIDs,
		Revision:         e.Revision,
		InstanceRevision: e.InstanceRevision,
	}
	if e.Known {
		resp.Subject = protoSubjectRecord(tenant.Subjects[subject])
	}
	for _, eb := range e.Bindings {
		resp.Bindings = append(resp.Bindings, &latchkeyv1.EffectiveBinding{
			Binding:    protoBinding(eb.Binding, eb.Role.Name),
			ViaGroupId: eb.ViaGroupID,
		})
	}
	if kind != "" {
		engineAction, ok := actionFromProto[action]
		if !ok {
			return nil, invalid(fmt.Errorf("unknown action %s", action))
		}
		d, err := snap.Check(engine.Request{
			Tenant: tenant.ID, Subject: subject, Kind: kind, Action: engineAction, ResourceID: req.Msg.GetResourceId(),
		})
		if err != nil {
			return nil, checkError(ctx, err)
		}
		resp.Decision = protoDecision(d)
	}
	return connect.NewResponse(resp), nil
}

// snapshotAt returns the snapshot to answer from. It is UNAVAILABLE once
// the snapshot has gone unconfirmed against the database for maxStaleness.
// With a revision to reach, it waits up to revisionWait for the snapshot to
// catch up, and caughtUp is false when it did not, which the caller answers
// as a deny. A failed read while waiting is the same as a timeout.
func (s *Server) snapshotAt(ctx context.Context, tenant string, rev, instanceRev uint64) (snap *engine.Snapshot, caughtUp bool, err error) {
	confirmed := s.snap.Confirmed()
	if snap = s.snap.Current(); snap == nil || confirmed.IsZero() || time.Since(confirmed) > s.maxStaleness {
		slog.WarnContext(ctx, "refusing checks from a stale snapshot", "confirmed", confirmed)
		return nil, false, connect.NewError(connect.CodeUnavailable, errors.New("policy snapshot cannot be confirmed against the database"))
	}
	if rev == 0 && instanceRev == 0 {
		return snap, true, nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, s.revisionWait)
	defer cancel()
	snap, err = s.snap.AtLeast(waitCtx, tenant, rev, instanceRev)
	switch {
	case snap == nil:
		return nil, false, connect.NewError(connect.CodeUnavailable, errors.New("policy snapshot is not loaded"))
	case err == nil:
		return snap, true, nil
	case ctx.Err() != nil:
		return nil, false, apiError(ctx, ctx.Err())
	case !errors.Is(err, context.DeadlineExceeded):
		slog.WarnContext(ctx, "waiting for a revision failed", "tenant", tenant, "revision", rev, "instance_revision", instanceRev, "error", err)
	}
	return snap, false, nil
}

// checkRequestOf reads a check. The engine checks the tenant, kind and
// resource id against the snapshot.
func checkRequestOf(msg *latchkeyv1.CheckRequest) (engine.Request, error) {
	subject, err := subjectOf(msg.GetSubject())
	if err != nil {
		return engine.Request{}, err
	}
	action, ok := actionFromProto[msg.GetAction()]
	if !ok {
		return engine.Request{}, fmt.Errorf("unknown action %s", msg.GetAction())
	}
	r := engine.Request{
		Tenant: msg.GetTenant(), Subject: subject, Kind: msg.GetKind(), Action: action, ResourceID: msg.GetResourceId(),
	}
	if msg.GetActor() != nil {
		actor, err := subjectOf(msg.GetActor())
		if err != nil {
			return engine.Request{}, fmt.Errorf("actor: %w", err)
		}
		r.Actor = &actor
	}
	return r, nil
}

// protoDecision converts a decision. Deny reasons share the proto's numbers.
func protoDecision(d engine.Decision) *latchkeyv1.CheckResponse {
	return &latchkeyv1.CheckResponse{
		Allowed:          d.Allowed,
		Revision:         d.Revision,
		BindingId:        d.BindingID,
		Reason:           latchkeyv1.DenyReason(d.Reason), //nolint:gosec // the reasons are a handful of small numbers
		InstanceRevision: d.InstanceRevision,
	}
}

// revisionTimeout is the deny for a check whose wait for its revision ran
// out, at the revisions the snapshot did reach.
func revisionTimeout(snap *engine.Snapshot, tenant string) *latchkeyv1.CheckResponse {
	d := engine.Decision{Reason: engine.RevisionTimeout, InstanceRevision: snap.InstanceRevision}
	if t, ok := snap.Tenants[tenant]; ok {
		d.Revision = t.Revision
	}
	return protoDecision(d)
}

// checkError turns a check the engine could not evaluate, which means a
// misconfigured caller, into the Connect error it sees.
func checkError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, engine.ErrTenantNotProvisioned):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, engine.ErrKindRetired):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, engine.ErrUnknownKind), errors.Is(err, engine.ErrActionNotSupported), errors.Is(err, engine.ErrMissingResourceID):
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return apiError(ctx, err)
}

// saveJIT saves a user a check treated just in time, once and in the
// background. Saving bumps no revision, so the snapshot does not reload for
// it, and checks keep treating the user just in time until the tenant's
// next reload. A failed save is logged and tried again on a later check.
func (s *Server) saveJIT(ctx context.Context, r engine.Request, d engine.Decision) {
	if !d.JustInTime {
		return
	}
	key := r.Tenant + "\x00" + r.Subject.String()
	if _, saving := s.jit.LoadOrStore(key, struct{}{}); saving {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reloadTimeout)
	go func() {
		defer cancel()
		if err := s.store.SaveJITSubject(ctx, r.Tenant, r.Subject); err != nil {
			s.jit.Delete(key)
			slog.WarnContext(ctx, "saving a just-in-time user failed", "tenant", r.Tenant, "subject", r.Subject.String(), "error", err)
		}
	}()
}
