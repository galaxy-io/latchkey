package latchkeytest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	"github.com/galaxy-io/latchkey"
	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/embedded"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
	"github.com/galaxy-io/latchkey/server"
)

// Admin is the subject Grant and Revoke write as, the first Admin of every
// tenant the Engine provisions. Checks for it answer as for any Admin.
const Admin = "user:latchkeytest"

// Engine is real Latchkey, embedded over an in-memory SQLite database, so a
// product's tests and production evaluate the same code. It is the
// product's Authorizer and Purger: build the interceptor under test with
// latchkey.ModeEmbedded. A tenant exists once something is granted in it,
// and starts as Latchkey creates one, with Everyone bound to Viewer, so
// every user reads every kind that is not admin-only. It is safe for
// concurrent use.
type Engine struct {
	lk *embedded.Latchkey

	mu       sync.Mutex
	tenants  map[string]bool  // provisioned
	roles    map[role]bool    // created
	bindings map[grant]string // the binding each grant made
	purged   []Purge
}

// Purge is one PurgeResource call the Engine received.
type Purge struct {
	Tenant, Kind, ResourceID string
}

// role is the one-permission custom role Grant binds.
type role struct {
	tenant, kind string
	action       latchkeyv1.Action
}

func (r role) name() string { return "latchkeytest " + r.kind + " " + actionName(r.action) }

type grant struct {
	role
	subject, id string
}

var (
	_ latchkey.Authorizer = (*Engine)(nil)
	_ latchkey.Purger     = (*Engine)(nil)
)

// NewEngine starts an Engine with reg's kinds registered. It stops and
// frees its database when t ends.
func NewEngine(t testing.TB, reg *latchkey.Registration) *Engine {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("latchkeytest: %v", err)
	}
	if err := store.Migrate(t.Context()); err != nil {
		_ = store.Close()
		t.Fatalf("latchkeytest: %v", err)
	}
	lk, err := embedded.New(t.Context(), store, reg.Domain(), nobody{})
	if err != nil {
		_ = store.Close()
		t.Fatalf("latchkeytest: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		lk.Run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		<-ran
		_ = store.Close()
	})
	if err := reg.Push(t.Context(), lk); err != nil {
		t.Fatalf("latchkeytest: registering %s: %v", reg.Domain(), err)
	}
	return &Engine{lk: lk, tenants: map[string]bool{}, roles: map[role]bool{}, bindings: map[grant]string{}}
}

// Grant allows subject, user:<id> or service:<id>, the action on kind in
// tenant: on the resource id, or on every resource of the kind when id is
// empty. It fails t on anything Latchkey refuses, such as read or create on
// one resource, which are checked on the tenant.
func (e *Engine) Grant(t testing.TB, tenant, subject, kind string, action latchkeyv1.Action, id string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	fail := func(err error) {
		t.Helper()
		t.Fatalf("latchkeytest: granting %s %s on %s %q: %v", subject, actionName(action), kind, id, err)
	}
	who, err := subjectOf(subject)
	if err != nil {
		fail(err)
	}
	ctx := t.Context()
	if !e.tenants[tenant] {
		admin, _ := subjectOf(Admin)
		if _, err := e.lk.EnsureTenant(ctx, connect.NewRequest(&latchkeyv1.EnsureTenantRequest{Tenant: tenant, FirstAdmin: admin})); err != nil {
			fail(err)
		}
		e.tenants[tenant] = true
	}
	admin := e.admin(tenant)
	// A binding names a stored subject.
	if _, err := admin.AddSubject(ctx, connect.NewRequest(&latchkeyv1.AddSubjectRequest{Tenant: tenant, Subject: who})); err != nil &&
		connect.CodeOf(err) != connect.CodeAlreadyExists {
		fail(err)
	}
	r := role{tenant, kind, action}
	if !e.roles[r] {
		if _, err := admin.CreateRole(ctx, connect.NewRequest(&latchkeyv1.CreateRoleRequest{
			Tenant: tenant, Name: r.name(), Permissions: []*latchkeyv1.Permission{{KindPattern: kind, Action: action}},
		})); err != nil {
			fail(err)
		}
		e.roles[r] = true
	}
	scope := &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Tenant{}}
	if id != "" {
		scope = &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: kind, Id: id}}}
	}
	resp, err := admin.CreateBinding(ctx, connect.NewRequest(&latchkeyv1.CreateBindingRequest{
		Tenant: tenant, Role: r.name(), Member: &latchkeyv1.Member{Member: &latchkeyv1.Member_Subject{Subject: who}}, Scope: scope,
	}))
	if err != nil {
		fail(err)
	}
	e.bindings[grant{r, subject, id}] = resp.Msg.GetBinding().GetId()
}

// Revoke takes back what Grant gave. Revoking what was never granted, or
// was purged since, changes nothing. It fails t on anything else.
func (e *Engine) Revoke(t testing.TB, tenant, subject, kind string, action latchkeyv1.Action, id string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	g := grant{role{tenant, kind, action}, subject, id}
	bindingID, ok := e.bindings[g]
	if !ok {
		return
	}
	delete(e.bindings, g)
	_, err := e.admin(tenant).DeleteBinding(t.Context(), connect.NewRequest(&latchkeyv1.DeleteBindingRequest{Tenant: tenant, BindingId: bindingID}))
	if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("latchkeytest: revoking %s %s on %s %q: %v", subject, actionName(action), kind, id, err)
	}
}

// Purged lists the purges received, in order.
func (e *Engine) Purged() []Purge {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Purge(nil), e.purged...)
}

// CheckBatch answers as Latchkey does.
func (e *Engine) CheckBatch(ctx context.Context, req *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error) {
	return e.lk.CheckBatch(ctx, req)
}

// PurgeResource records the purge, then purges as Latchkey does.
func (e *Engine) PurgeResource(ctx context.Context, req *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error) {
	m := req.Msg
	e.mu.Lock()
	e.purged = append(e.purged, Purge{Tenant: m.GetTenant(), Kind: m.GetKind(), ResourceID: m.GetResourceId()})
	e.mu.Unlock()
	return e.lk.PurgeResource(ctx, req)
}

// admin is the API as the tenant's Admin sees it.
func (e *Engine) admin(tenant string) server.Local {
	return e.lk.As(identity.Caller{Subject: engine.Subject{Type: engine.User, ID: strings.TrimPrefix(Admin, "user:")}, Tenant: tenant})
}

func subjectOf(s string) (*latchkeyv1.Subject, error) {
	typ, id, _ := strings.Cut(s, ":")
	switch typ {
	case "user":
		return &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: id}, nil
	case "service":
		return &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE, Id: id}, nil
	}
	return nil, errors.New("a subject is user:<id> or service:<id>")
}

func actionName(a latchkeyv1.Action) string {
	return strings.ToLower(strings.TrimPrefix(a.String(), "ACTION_"))
}

// nobody authenticates no one: the Engine mounts no API.
type nobody struct{}

func (nobody) Authenticate(context.Context, http.Header) (identity.Caller, error) {
	return identity.Caller{}, errors.New("latchkeytest mounts no API")
}
