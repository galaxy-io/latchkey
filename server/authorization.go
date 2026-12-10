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

const (
	// revisionWait bounds the wait for a min_revision or
	// min_instance_revision before the check denies.
	revisionWait = 2 * time.Second
	// maxBatch caps the checks in one CheckBatch, as the SDK does.
	maxBatch = 1000
)

// authorizationService implements AuthorizationService, the hot path. Every
// answer comes from the snapshot.
type authorizationService struct{ *Server }

var _ latchkeyv1connect.AuthorizationServiceHandler = authorizationService{}

func (a authorizationService) Check(ctx context.Context, req *connect.Request[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
	defer a.metrics.timeCheck(ctx, time.Now())
	check, err := checkRequestOf(req.Msg)
	if err != nil {
		return nil, invalid(err)
	}
	snap, timedOut, err := a.snapshotFor(ctx, check.Tenant, req.Msg.GetMinRevision(), req.Msg.GetMinInstanceRevision())
	if err != nil {
		return nil, err
	}
	if err := a.mayAsk(ctx, snap, check.Tenant, check.Subject); err != nil {
		return nil, err
	}
	if timedOut {
		a.metrics.timedOut(ctx)
		return connect.NewResponse(revisionTimeout(snap, check.Tenant)), nil
	}
	d, err := snap.Check(check)
	if err != nil {
		return nil, checkError(err)
	}
	a.saveIfNew(ctx, check, d)
	a.metrics.decided(ctx, decision{check.Kind, check.Action, d.Allowed}, 1)
	if d.Reason == engine.TenantNotProvisioned {
		a.metrics.notProvisioned(ctx)
	}
	return connect.NewResponse(checkResponse(d)), nil
}

// CheckBatch evaluates every check against one snapshot. The checks name
// one tenant, and one check no snapshot could answer fails the batch.
func (a authorizationService) CheckBatch(ctx context.Context, req *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error) {
	defer a.metrics.timeCheck(ctx, time.Now())
	checks, minRev, minInstanceRev, err := batchOf(req.Msg)
	if err != nil {
		return nil, invalid(err)
	}
	tenant := checks[0].Tenant
	snap, timedOut, err := a.snapshotFor(ctx, tenant, minRev, minInstanceRev)
	if err != nil {
		return nil, err
	}
	for _, check := range checks {
		if err := a.mayAsk(ctx, snap, tenant, check.Subject); err != nil {
			return nil, err
		}
	}
	resp := &latchkeyv1.CheckBatchResponse{Results: make([]*latchkeyv1.CheckResponse, len(checks))}
	decisions := map[decision]int64{}
	missing := false
	for i, check := range checks {
		if timedOut {
			resp.Results[i] = revisionTimeout(snap, tenant)
			continue
		}
		d, err := snap.Check(check)
		if err != nil {
			return nil, checkError(fmt.Errorf("check %d: %w", i, err))
		}
		a.saveIfNew(ctx, check, d)
		decisions[decision{check.Kind, check.Action, d.Allowed}]++
		missing = missing || d.Reason == engine.TenantNotProvisioned
		resp.Results[i] = checkResponse(d)
	}
	if timedOut {
		a.metrics.timedOut(ctx)
	}
	if missing {
		a.metrics.notProvisioned(ctx)
	}
	for d, n := range decisions {
		a.metrics.decided(ctx, d, n)
	}
	resp.Revision, resp.InstanceRevision = revisionsOf(snap, tenant)
	return connect.NewResponse(resp), nil
}

// ExplainAccess reports a subject's effective access, and with a kind and
// action, the decision for that one check. It saves nobody: explaining an
// unseen user does not make it known.
func (a authorizationService) ExplainAccess(ctx context.Context, req *connect.Request[latchkeyv1.ExplainAccessRequest]) (*connect.Response[latchkeyv1.ExplainAccessResponse], error) {
	subject, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	var check *engine.Request
	if req.Msg.GetKind() != "" || req.Msg.GetAction() != latchkeyv1.Action_ACTION_UNSPECIFIED {
		action, ok := actionFromProto[req.Msg.GetAction()]
		if req.Msg.GetKind() == "" || !ok {
			return nil, invalid(errors.New("a decision needs both a kind and an action"))
		}
		check = &engine.Request{
			Tenant: req.Msg.GetTenant(), Subject: subject, Kind: req.Msg.GetKind(),
			Action: action, ResourceID: req.Msg.GetResourceId(),
		}
	}
	snap, _, err := a.snapshotFor(ctx, req.Msg.GetTenant(), 0, 0)
	if err != nil {
		return nil, err
	}
	if err := a.mayAsk(ctx, snap, req.Msg.GetTenant(), subject); err != nil {
		return nil, err
	}
	e, err := snap.Explain(req.Msg.GetTenant(), subject)
	if err != nil {
		return nil, checkError(err)
	}
	resp := explainResponse(subject, e)
	if check != nil {
		d, err := snap.Check(*check)
		if err != nil {
			return nil, checkError(err)
		}
		resp.Decision = checkResponse(d)
	}
	return connect.NewResponse(resp), nil
}

// snapshotFor returns the snapshot to answer about tenant from. When the
// snapshot lacks the tenant, or is behind a revision the caller asked for,
// it reads the database once, retrying only failed reads for up to
// revisionWait, and reports timedOut if the database had not reached the
// revisions either. If no read succeeded it refuses with Unavailable: the
// answer is unknown, not a deny, and the caller may retry. It also refuses
// with Unavailable when the tenant's policy has gone unconfirmed past the
// limit; a successful read here counts as confirming.
func (a authorizationService) snapshotFor(ctx context.Context, tenant string, rev, instanceRev uint64) (_ *engine.Snapshot, timedOut bool, _ error) {
	if cur := a.snap.Current(); !reaches(cur, tenant, rev, instanceRev) {
		waitCtx, cancel := context.WithTimeout(ctx, revisionWait)
		// The snapshot it returns is not kept: the one answered from is
		// taken below, after the confirmation, and is at least as new.
		_, err := a.snap.AtLeast(waitCtx, tenant, rev, instanceRev)
		cancel()
		if ctx.Err() != nil {
			return nil, false, ctx.Err() // Connect maps it to Canceled or DeadlineExceeded
		}
		if err != nil {
			slog.WarnContext(ctx, "reading revisions for a check failed", "tenant", tenant, "error", err)
			return nil, false, connect.NewError(connect.CodeUnavailable, errors.New("policy could not be read from the database"))
		}
	}
	// Read the confirmation, then take the snapshot to answer from. A
	// confirmation only ever vouches for policy already published, so the
	// snapshot is at least as new as what was confirmed. The other order
	// could pair a fresh confirmation with an older snapshot.
	confirmed := a.snap.Confirmed(tenant)
	snap := a.snap.Current()
	if since := time.Since(confirmed); since > a.maxStaleness {
		return nil, false, connect.NewError(connect.CodeUnavailable,
			fmt.Errorf("policy not confirmed against the database for %s", since.Round(time.Second)))
	}
	// A tenant the snapshot lacks is not provisioned: the engine says so.
	_, held := snap.Tenants[tenant]
	return snap, held && !reaches(snap, tenant, rev, instanceRev), nil
}

// reaches reports whether snap holds tenant at rev or later and the kinds at
// instanceRev or later.
func reaches(snap *engine.Snapshot, tenant string, rev, instanceRev uint64) bool {
	t, held := snap.Tenants[tenant]
	return held && t.Revision >= rev && snap.InstanceRevision >= instanceRev
}

// saveIfNew queues a user the check let in unseen. A caller acting as
// someone else saves nobody, since they may only read (rules.go).
func (a authorizationService) saveIfNew(ctx context.Context, check engine.Request, d engine.Decision) {
	if d.JustInTime && callerOf(ctx).Impersonator == "" {
		a.jit.add(jitUser{tenant: check.Tenant, subject: check.Subject})
	}
}

// revisionTimeout is the deny for a check whose revisions never arrived.
func revisionTimeout(snap *engine.Snapshot, tenant string) *latchkeyv1.CheckResponse {
	rev, instanceRev := revisionsOf(snap, tenant)
	return &latchkeyv1.CheckResponse{
		Reason:           latchkeyv1.DenyReason_DENY_REASON_REVISION_TIMEOUT,
		Revision:         rev,
		InstanceRevision: instanceRev,
	}
}

// revisionsOf is the snapshot's revisions for tenant, zero for a tenant it
// lacks.
func revisionsOf(snap *engine.Snapshot, tenant string) (rev, instanceRev uint64) {
	if t, ok := snap.Tenants[tenant]; ok {
		rev = t.Revision
	}
	return rev, snap.InstanceRevision
}

// batchOf reads a batch: one tenant, at least one check and at most
// maxBatch. The batch waits for the highest revisions any check asks for.
func batchOf(req *latchkeyv1.CheckBatchRequest) (checks []engine.Request, minRev, minInstanceRev uint64, err error) {
	switch n := len(req.GetChecks()); {
	case n == 0:
		return nil, 0, 0, errors.New("a batch needs at least one check")
	case n > maxBatch:
		return nil, 0, 0, fmt.Errorf("a batch holds at most %d checks, not %d", maxBatch, n)
	}
	checks = make([]engine.Request, len(req.GetChecks()))
	for i, c := range req.GetChecks() {
		if checks[i], err = checkRequestOf(c); err != nil {
			return nil, 0, 0, fmt.Errorf("check %d: %w", i, err)
		}
		if checks[i].Tenant != checks[0].Tenant {
			return nil, 0, 0, fmt.Errorf("check %d names tenant %q, not %q: a batch is one tenant", i, checks[i].Tenant, checks[0].Tenant)
		}
		minRev = max(minRev, c.GetMinRevision())
		minInstanceRev = max(minInstanceRev, c.GetMinInstanceRevision())
	}
	return checks, minRev, minInstanceRev, nil
}
