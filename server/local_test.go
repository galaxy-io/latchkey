package server_test

import (
	"context"
	"reflect"
	"testing"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/server"
)

// Local applies the same rules as the mounted API: every caller gets the
// same answer from each Local method as from the RPC it stands for. Each
// request changes nothing the second time it runs, so the two calls see the
// same state.
func TestLocalAppliesTheRules(t *testing.T) {
	a := seedAcme(t)
	ctx := t.Context()
	user := func(id string) *latchkeyv1.Subject {
		return &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: id}
	}
	calls := []struct {
		name    string
		mounted func(token string) error
		local   func(l localAPI) error
	}{
		{
			"CheckBatch",
			func(tok string) error {
				_, err := a.authz.CheckBatch(ctx, as(tok, checkBob(a)))
				return err
			},
			func(l localAPI) error { _, err := l.CheckBatch(ctx, connect.NewRequest(checkBob(a))); return err },
		},
		{
			"PurgeResource",
			func(tok string) error { _, err := a.bindings.PurgeResource(ctx, as(tok, purgeP9())); return err },
			func(l localAPI) error { _, err := l.PurgeResource(ctx, connect.NewRequest(purgeP9())); return err },
		},
		{
			"RegisterDomain",
			func(tok string) error { _, err := a.domains.RegisterDomain(ctx, as(tok, pushFilament())); return err },
			func(l localAPI) error {
				_, err := l.RegisterDomain(ctx, connect.NewRequest(pushFilament()))
				return err
			},
		},
		{
			"EnsureTenant",
			func(tok string) error { _, err := a.tenants.EnsureTenant(ctx, as(tok, ensureAcme())); return err },
			func(l localAPI) error { _, err := l.EnsureTenant(ctx, connect.NewRequest(ensureAcme())); return err },
		},
		{
			"CreateRole", // viewer is built in, so an allowed call conflicts
			func(tok string) error { _, err := a.roles.CreateRole(ctx, as(tok, createViewer())); return err },
			func(l localAPI) error { _, err := l.CreateRole(ctx, connect.NewRequest(createViewer())); return err },
		},
		{
			"CreateBinding", // an existing binding comes back unchanged
			func(tok string) error { _, err := a.bindings.CreateBinding(ctx, as(tok, bindBobOnP1())); return err },
			func(l localAPI) error { _, err := l.CreateBinding(ctx, connect.NewRequest(bindBobOnP1())); return err },
		},
		{
			"DeleteBinding", // no such binding, so an allowed call is not found
			func(tok string) error {
				_, err := a.bindings.DeleteBinding(ctx, as(tok, deleteNoBinding()))
				return err
			},
			func(l localAPI) error {
				_, err := l.DeleteBinding(ctx, connect.NewRequest(deleteNoBinding()))
				return err
			},
		},
		{
			"AddSubject", // bob is stored, so an allowed call conflicts
			func(tok string) error {
				_, err := a.subjects.AddSubject(ctx, as(tok, &latchkeyv1.AddSubjectRequest{Tenant: "acme", Subject: user("bob")}))
				return err
			},
			func(l localAPI) error {
				_, err := l.AddSubject(ctx, connect.NewRequest(&latchkeyv1.AddSubjectRequest{Tenant: "acme", Subject: user("bob")}))
				return err
			},
		},
	}
	if n := reflect.TypeFor[server.Local]().NumMethod(); n != len(calls) {
		t.Fatalf("Local has %d methods and the test calls %d: add the new one", n, len(calls))
	}
	code := func(err error) string {
		if err == nil {
			return "ok"
		}
		return connect.CodeOf(err).String()
	}
	allowed := map[string]int{}
	for _, c := range calls {
		for token, caller := range known {
			want := code(c.mounted(token))
			got := code(c.local(a.srv.Local(caller)))
			if got != want {
				t.Errorf("%s as %s: Local = %v, mounted = %v", c.name, token, got, want)
			}
			if want != connect.CodePermissionDenied.String() {
				allowed[c.name]++
			}
		}
	}
	// Each call must be allowed for someone, or the test proves only
	// that both paths deny.
	for _, c := range calls {
		if allowed[c.name] == 0 {
			t.Errorf("no caller may make %s", c.name)
		}
	}
}

// localAPI is what the test calls on a Local.
type localAPI interface {
	CheckBatch(context.Context, *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error)
	PurgeResource(context.Context, *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error)
	RegisterDomain(context.Context, *connect.Request[latchkeyv1.RegisterDomainRequest]) (*connect.Response[latchkeyv1.RegisterDomainResponse], error)
	EnsureTenant(context.Context, *connect.Request[latchkeyv1.EnsureTenantRequest]) (*connect.Response[latchkeyv1.EnsureTenantResponse], error)
	CreateRole(context.Context, *connect.Request[latchkeyv1.CreateRoleRequest]) (*connect.Response[latchkeyv1.CreateRoleResponse], error)
	CreateBinding(context.Context, *connect.Request[latchkeyv1.CreateBindingRequest]) (*connect.Response[latchkeyv1.CreateBindingResponse], error)
	DeleteBinding(context.Context, *connect.Request[latchkeyv1.DeleteBindingRequest]) (*connect.Response[latchkeyv1.DeleteBindingResponse], error)
	AddSubject(context.Context, *connect.Request[latchkeyv1.AddSubjectRequest]) (*connect.Response[latchkeyv1.AddSubjectResponse], error)
}

func checkBob(a acme) *latchkeyv1.CheckBatchRequest {
	return &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{a.on(bob, pipeline, update, "p1")}}
}

func purgeP9() *latchkeyv1.PurgeResourceRequest {
	return &latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: pipeline, ResourceId: "p9"}
}

func pushFilament() *latchkeyv1.RegisterDomainRequest {
	return &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: []*latchkeyv1.Kind{
		{Name: pipeline, Actions: []latchkeyv1.Action{read, latchkeyv1.Action_ACTION_CREATE, update, del, invoke}, ResourceScoped: true},
		{Name: run, Actions: []latchkeyv1.Action{read}, ParentKind: pipeline},
		{Name: legacy, Actions: []latchkeyv1.Action{read}},
	}}
}

func ensureAcme() *latchkeyv1.EnsureTenantRequest {
	return &latchkeyv1.EnsureTenantRequest{Tenant: "acme"}
}

func createViewer() *latchkeyv1.CreateRoleRequest {
	return &latchkeyv1.CreateRoleRequest{Tenant: "acme", Name: "viewer", Permissions: []*latchkeyv1.Permission{{KindPattern: pipeline, Action: read}}}
}

func bindBobOnP1() *latchkeyv1.CreateBindingRequest {
	return &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "creator",
		Member: &latchkeyv1.Member{Member: &latchkeyv1.Member_Subject{Subject: subject(bob)}},
		Scope:  &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: pipeline, Id: "p1"}}},
	}
}

func deleteNoBinding() *latchkeyv1.DeleteBindingRequest {
	return &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: "00000000-0000-4000-8000-000000000000"}
}
