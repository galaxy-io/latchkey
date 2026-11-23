package latchkeytest

import (
	"context"
	"fmt"
	"sync"

	"connectrpc.com/connect"

	"github.com/galaxy-io/latchkey"
	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// Engine is an in-memory Latchkey for a product's unit tests, an Authorizer
// and a Purger that allow exactly what the test grants. It has no roles,
// groups or Everyone: a grant is one action on one kind. It is safe for
// concurrent use. Build the interceptor under test with
// latchkey.WithDecisionCacheTTL(0), since the cache would otherwise serve a
// decision from before a Grant or Revoke.
type Engine struct {
	mu       sync.Mutex
	grants   map[grant]bool
	purged   []Purge
	revision uint64
}

// Purge is one PurgeResource call the Engine received.
type Purge struct {
	Tenant, Kind, ResourceID string
}

type grant struct {
	tenant, subject, kind string
	action                latchkeyv1.Action
	id                    string // empty grants every resource of the kind
}

var (
	_ latchkey.Authorizer = (*Engine)(nil)
	_ latchkey.Purger     = (*Engine)(nil)
)

// NewEngine returns an Engine that allows nothing.
func NewEngine() *Engine { return &Engine{grants: map[grant]bool{}} }

// Grant allows subject, user:<id> or service:<id>, the action on kind in
// tenant: on the resource id, or on every resource of the kind when id is
// empty. read and create are checked on the tenant, so grant them with no id.
func (e *Engine) Grant(tenant, subject, kind string, action latchkeyv1.Action, id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.grants[grant{tenant, subject, kind, action, id}] = true
	e.revision++
}

// Revoke takes back what Grant gave.
func (e *Engine) Revoke(tenant, subject, kind string, action latchkeyv1.Action, id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.grants, grant{tenant, subject, kind, action, id})
	e.revision++
}

// Purged lists the purges received, in order.
func (e *Engine) Purged() []Purge {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Purge(nil), e.purged...)
}

// CheckBatch answers every check from the grants.
func (e *Engine) CheckBatch(_ context.Context, req *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	resp := &latchkeyv1.CheckBatchResponse{Revision: e.revision}
	for _, c := range req.Msg.GetChecks() {
		subject, err := subjectName(c.GetSubject())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		g := grant{c.GetTenant(), subject, c.GetKind(), c.GetAction(), c.GetResourceId()}
		allowed := e.grants[g]
		if !allowed && g.id != "" {
			g.id = ""
			allowed = e.grants[g]
		}
		r := &latchkeyv1.CheckResponse{Allowed: allowed, Revision: e.revision}
		if !allowed {
			r.Reason = latchkeyv1.DenyReason_DENY_REASON_NO_BINDING
		}
		resp.Results = append(resp.Results, r)
	}
	return connect.NewResponse(resp), nil
}

// PurgeResource records the purge and drops the grants on that resource.
func (e *Engine) PurgeResource(_ context.Context, req *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := req.Msg
	e.purged = append(e.purged, Purge{Tenant: m.GetTenant(), Kind: m.GetKind(), ResourceID: m.GetResourceId()})
	for g := range e.grants {
		if g.tenant == m.GetTenant() && g.kind == m.GetKind() && g.id == m.GetResourceId() {
			delete(e.grants, g)
		}
	}
	e.revision++
	return connect.NewResponse(&latchkeyv1.PurgeResourceResponse{Revision: e.revision}), nil
}

func subjectName(s *latchkeyv1.Subject) (string, error) {
	switch s.GetType() {
	case latchkeyv1.SubjectType_SUBJECT_TYPE_USER:
		return "user:" + s.GetId(), nil
	case latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE:
		return "service:" + s.GetId(), nil
	}
	return "", fmt.Errorf("latchkeytest: subject %q has no type", s.GetId())
}
