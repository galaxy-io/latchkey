package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/galaxy-io/latchkey"
	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// bearer sends token on every call, as a product's service credentials.
func bearer(token string) connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set("Authorization", "Bearer "+token)
			return next(ctx, req)
		}
	})
}

// filamentRegistration is a product registering filament.pipeline, and
// still declaring filament.legacy, which seedAcme retires, as a replica
// from before the retirement would.
func filamentRegistration(t *testing.T) *latchkey.Registration {
	t.Helper()
	svc := &descriptorpb.ServiceDescriptorProto{Name: proto.String("Pipelines"), Options: &descriptorpb.ServiceOptions{}}
	proto.SetExtension(svc.Options, latchkeyv1.E_Kind, []*latchkeyv1.Kind{
		{Name: "pipeline", Actions: []latchkeyv1.Action{read, latchkeyv1.Action_ACTION_CREATE, latchkeyv1.Action_ACTION_UPDATE, del, invoke}, ResourceScoped: true},
		{Name: "run", Actions: []latchkeyv1.Action{read}, ParentKind: "pipeline"},
		{Name: "legacy", Actions: []latchkeyv1.Action{read}},
	})
	method := func(name string, r *latchkeyv1.Requirement) *descriptorpb.MethodDescriptorProto {
		opts := &descriptorpb.MethodOptions{}
		proto.SetExtension(opts, latchkeyv1.E_Requires, []*latchkeyv1.Requirement{r})
		return &descriptorpb.MethodDescriptorProto{
			Name: proto.String(name), InputType: proto.String(".latchkey.v1.CheckRequest"),
			OutputType: proto.String(".latchkey.v1.CheckResponse"), Options: opts,
		}
	}
	svc.Method = []*descriptorpb.MethodDescriptorProto{
		method("Get", &latchkeyv1.Requirement{Action: read}),
		method("Delete", &latchkeyv1.Requirement{Action: del, IdField: "resource_id"}),
		method("Legacy", &latchkeyv1.Requirement{Kind: "legacy", Action: read}),
	}
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: proto.String("product/v1/" + t.Name() + ".proto"), Package: proto.String("product.v1"), Syntax: proto.String("proto3"),
		Dependency: []string{"latchkey/v1/authorization.proto"}, Service: []*descriptorpb.ServiceDescriptorProto{svc},
	}, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := latchkey.NewRegistration("filament", "1.0.0", []protoreflect.ServiceDescriptor{fd.Services().Get(0)})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

type userKey struct{}

// A product enforcing through the SDK against a real Latchkey: bob may
// update only p1 through a plain route, and deleting p1 through a Connect
// handler purges his binding through Run.
func TestSDKEnforcesAgainstTheServer(t *testing.T) {
	a := seedAcme(t)
	remote := latchkey.NewRemote(http.DefaultClient, a.url, connect.WithInterceptors(bearer("filament")))
	caller := func(ctx context.Context) (string, *latchkeyv1.Subject, bool) {
		u, _ := ctx.Value(userKey{}).(string)
		return "acme", &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: u}, u != ""
	}
	ic, err := filamentRegistration(t).Interceptor(latchkey.ModeRemote, remote, caller,
		latchkey.WithDecisionCacheTTL(0), latchkey.WithPurger(remote))
	if err != nil {
		t.Fatal(err)
	}
	go ic.Run(t.Context())
	route, err := ic.HTTP(&latchkeyv1.Requirement{Kind: pipeline, Action: update},
		func(r *http.Request) string { return r.URL.Query().Get("id") },
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	if err != nil {
		t.Fatal(err)
	}
	do := func(user, pipelineID string) int {
		r := httptest.NewRequest(http.MethodPost, "/update?id="+pipelineID, nil)
		r = r.WithContext(context.WithValue(r.Context(), userKey{}, user))
		w := httptest.NewRecorder()
		route.ServeHTTP(w, r)
		return w.Code
	}
	// The seed went to the store. A check at its revision brings the
	// snapshot up to it.
	a.check(t, "filament", a.on(bob, pipeline, update, "p1"))
	if got := do("bob", "p1"); got != http.StatusNoContent {
		t.Fatalf("bob on p1 = %d, want 204", got)
	}
	for _, tc := range []struct {
		user, id string
		want     int
	}{
		{"bob", "p2", http.StatusForbidden},
		{"eve", "p1", http.StatusForbidden},
		{"alice", "p1", http.StatusForbidden},
		{"", "p1", http.StatusUnauthorized},
	} {
		if got := do(tc.user, tc.id); got != tc.want {
			t.Errorf("%s on %s = %d, want %d", tc.user, tc.id, got, tc.want)
		}
	}

	// Bob deletes p1 through the product's Connect handler.
	const deleteProcedure = "/product.v1.Pipelines/Delete"
	product := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connect.NewUnaryHandler(deleteProcedure, func(context.Context, *connect.Request[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
			return connect.NewResponse(&latchkeyv1.CheckResponse{}), nil
		}, ic.HandlerOption()).ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, r.Header.Get("X-User"))))
	}))
	t.Cleanup(product.Close)
	client := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](product.Client(), product.URL+deleteProcedure)
	deleteP1 := func(user string) error {
		req := connect.NewRequest(&latchkeyv1.CheckRequest{ResourceId: "p1"})
		req.Header().Set("X-User", user)
		_, err := client.CallUnary(t.Context(), req)
		return err
	}
	if err := deleteP1("alice"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("alice deleting p1 = %v, want permission_denied", err)
	}
	if err := deleteP1("bob"); err != nil {
		t.Fatalf("bob deleting p1: %v", err)
	}
	// The purge runs in the background, then drops bob's binding on p1.
	deadline := time.Now().Add(10 * time.Second)
	for do("bob", "p1") != http.StatusForbidden {
		if time.Now().After(deadline) {
			t.Fatal("bob's binding on p1 was never purged")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Through the SDK, a request in a missing tenant and one on a retired kind
// are refused as denies that name their reason, not as Latchkey failing.
func TestSDKDeniesMissingTenantsAndRetiredKinds(t *testing.T) {
	a := seedAcme(t)
	a.check(t, "filament", a.on(bob, pipeline, read, "")) // caught up to the seed
	remote := latchkey.NewRemote(http.DefaultClient, a.url, connect.WithInterceptors(bearer("filament")))
	ic, err := filamentRegistration(t).Interceptor(latchkey.ModeRemote, remote, inTenant, latchkey.WithDecisionCacheTTL(0))
	if err != nil {
		t.Fatal(err)
	}
	wantDenied(t, ic, "/product.v1.Pipelines/Get", "acme", "")
	wantDenied(t, ic, "/product.v1.Pipelines/Get", "initech", "tenant_not_provisioned")
	wantDenied(t, ic, "/product.v1.Pipelines/Legacy", "acme", "kind_retired")
}

// inTenant is bob, in the tenant the request's context names.
func inTenant(ctx context.Context) (string, *latchkeyv1.Subject, bool) {
	tenant, _ := ctx.Value(userKey{}).(string)
	return tenant, &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "bob"}, true
}

// wantDenied calls procedure through a Connect handler behind ic, as bob in
// tenant. An empty reason wants the call allowed.
func wantDenied(t *testing.T, ic *latchkey.Interceptor, procedure, tenant, reason string) {
	t.Helper()
	product := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connect.NewUnaryHandler(procedure, func(context.Context, *connect.Request[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
			return connect.NewResponse(&latchkeyv1.CheckResponse{}), nil
		}, ic.HandlerOption()).ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, tenant)))
	}))
	defer product.Close()
	client := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](product.Client(), product.URL+procedure)
	_, err := client.CallUnary(t.Context(), connect.NewRequest(&latchkeyv1.CheckRequest{}))
	switch {
	case reason == "" && err != nil:
		t.Errorf("%s in %s = %v, want allowed", procedure, tenant, err)
	case reason != "" && (connect.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), reason)):
		t.Errorf("%s in %s = %v, want permission_denied naming %s", procedure, tenant, err, reason)
	}
}
