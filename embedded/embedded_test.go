package embedded_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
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
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/embedded"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

const (
	pipeline = "filament.pipeline"
	legacy   = "filament.legacy"
)

var (
	read   = latchkeyv1.Action_ACTION_READ
	update = latchkeyv1.Action_ACTION_UPDATE
	del    = latchkeyv1.Action_ACTION_DELETE

	derek = identity.Caller{Subject: engine.Subject{Type: engine.User, ID: "derek"}, Tenant: "acme"}
)

// tokens is the product's authenticator in these tests: a bearer token is
// the caller's name.
type tokens map[string]identity.Caller

func (c tokens) Authenticate(_ context.Context, h http.Header) (identity.Caller, error) {
	caller, ok := c[strings.TrimPrefix(h.Get("Authorization"), "Bearer ")]
	if !ok {
		return identity.Caller{}, errors.New("unknown token")
	}
	return caller, nil
}

// open is a migrated in-memory SQLite store.
func open(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return store
}

// start is Filament with Latchkey embedded: its kinds pushed, acme
// provisioned with derek as its first Admin, and Latchkey's background work
// running until the test ends.
func start(t *testing.T, store datastore.Store) (*embedded.Latchkey, *latchkey.Registration) {
	t.Helper()
	lk, err := embedded.New(t.Context(), store, "filament", tokens{
		"derek":    derek,
		"ivan":     {Subject: engine.Subject{Type: engine.User, ID: "ivan"}, Tenant: "initech"},
		"filament": {Subject: engine.Subject{Type: engine.Service, ID: "filament"}},
		// The product's id from inside a tenant is any service there.
		"tenant-filament": {Subject: engine.Subject{Type: engine.Service, ID: "filament"}, Tenant: "acme"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		lk.Run(ctx)
	}()
	t.Cleanup(func() { stop(); <-ran })
	reg := registration(t)
	if err := reg.Push(t.Context(), lk); err != nil {
		t.Fatal(err)
	}
	if _, err := lk.EnsureTenant(t.Context(), connect.NewRequest(&latchkeyv1.EnsureTenantRequest{
		Tenant: "acme", FirstAdmin: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "derek"},
	})); err != nil {
		t.Fatal(err)
	}
	return lk, reg
}

// registration is Filament registering filament.pipeline, with a Get that
// reads and a Delete that deletes the pipeline it names, and
// filament.legacy, with a Legacy that reads it.
func registration(t *testing.T) *latchkey.Registration {
	t.Helper()
	svc := &descriptorpb.ServiceDescriptorProto{Name: proto.String("Pipelines"), Options: &descriptorpb.ServiceOptions{}}
	proto.SetExtension(svc.Options, latchkeyv1.E_Kind, []*latchkeyv1.Kind{
		{Name: "pipeline", Actions: []latchkeyv1.Action{read, update, del}, ResourceScoped: true},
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

// The product enforces with no Latchkey service: derek grants bob update on
// p1 in process, the SDK answers from the product's own snapshot, and
// deleting p1 purges bob's binding.
func TestEmbeddedEnforces(t *testing.T) {
	lk, reg := start(t, open(t))
	admin := lk.As(derek)
	bob := &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "bob"}
	if _, err := admin.AddSubject(t.Context(), connect.NewRequest(&latchkeyv1.AddSubjectRequest{Tenant: "acme", Subject: bob})); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CreateBinding(t.Context(), connect.NewRequest(&latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "creator",
		Member: &latchkeyv1.Member{Member: &latchkeyv1.Member_Subject{Subject: bob}},
		Scope:  &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: pipeline, Id: "p1"}}},
	})); err != nil {
		t.Fatal(err)
	}

	caller := func(ctx context.Context) (string, *latchkeyv1.Subject, bool) {
		u, _ := ctx.Value(userKey{}).(string)
		return "acme", &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: u}, u != ""
	}
	ic, err := reg.Interceptor(latchkey.ModeEmbedded, lk, caller, latchkey.WithPurger(lk))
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
	for _, tc := range []struct {
		user, id string
		want     int
	}{
		{"bob", "p1", http.StatusNoContent},
		{"bob", "p2", http.StatusForbidden},
		{"alice", "p1", http.StatusForbidden}, // reads through Everyone, nothing more
		{"derek", "p2", http.StatusNoContent}, // Admin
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
	req := connect.NewRequest(&latchkeyv1.CheckRequest{ResourceId: "p1"})
	req.Header().Set("X-User", "bob")
	if _, err := client.CallUnary(t.Context(), req); err != nil {
		t.Fatalf("bob deleting p1: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for do("bob", "p1") != http.StatusForbidden {
		if time.Now().After(deadline) {
			t.Fatal("bob's binding on p1 was never purged")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Embedded, a request in a missing tenant and one on a retired kind are
// refused as denies that name their reason, not as Latchkey failing.
func TestEmbeddedDeniesMissingTenantsAndRetiredKinds(t *testing.T) {
	store := open(t)
	lk, reg := start(t, store)
	caller := func(ctx context.Context) (string, *latchkeyv1.Subject, bool) {
		tenant, _ := ctx.Value(userKey{}).(string)
		return tenant, &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "bob"}, true
	}
	ic, err := reg.Interceptor(latchkey.ModeEmbedded, lk, caller)
	if err != nil {
		t.Fatal(err)
	}
	call := func(procedure, tenant string) error {
		product := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			connect.NewUnaryHandler(procedure, func(context.Context, *connect.Request[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
				return connect.NewResponse(&latchkeyv1.CheckResponse{}), nil
			}, ic.HandlerOption()).ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, tenant)))
		}))
		defer product.Close()
		client := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](product.Client(), product.URL+procedure)
		_, err := client.CallUnary(t.Context(), connect.NewRequest(&latchkeyv1.CheckRequest{}))
		return err
	}
	deniedAs := func(err error, reason string) bool {
		return connect.CodeOf(err) == connect.CodePermissionDenied && strings.Contains(err.Error(), reason)
	}
	const get, old = "/product.v1.Pipelines/Get", "/product.v1.Pipelines/Legacy"

	if err := call(get, "initech"); !deniedAs(err, "tenant_not_provisioned") {
		t.Errorf("Get in a missing tenant = %v, want permission_denied naming tenant_not_provisioned", err)
	}
	if err := call(old, "acme"); err != nil {
		t.Fatalf("Legacy before the kind is retired: %v", err)
	}
	if _, err := store.WriteInstance(t.Context(), datastore.Actor{ID: "test"}, func(tx datastore.InstanceTx) error {
		return tx.RetireKind(t.Context(), legacy)
	}); err != nil {
		t.Fatal(err)
	}
	// The snapshot picks the retirement up in the background.
	deadline := time.Now().Add(10 * time.Second)
	for err := call(old, "acme"); !deniedAs(err, "kind_retired"); err = call(old, "acme") {
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("Legacy on a retired kind = %v, want permission_denied naming kind_retired", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := call(get, "acme"); err != nil {
		t.Errorf("Get beside a retired kind = %v, want allowed", err)
	}
}

// The product's own identity owns its domain and nothing else: it may
// push its kinds, but not another domain's, and it may not write a tenant's
// policy.
func TestEmbeddedOwnsOnlyItsDomain(t *testing.T) {
	lk, _ := start(t, open(t))
	_, err := lk.RegisterDomain(t.Context(), connect.NewRequest(&latchkeyv1.RegisterDomainRequest{Domain: "alchemy", Version: "1.0.0"}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("pushing alchemy = %v, want permission_denied", err)
	}
	_, err = lk.As(identity.Caller{Subject: engine.Subject{Type: engine.Service, ID: "filament"}}).CreateBinding(t.Context(),
		connect.NewRequest(&latchkeyv1.CreateBindingRequest{Tenant: "acme", Role: "admin"}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("the product writing acme's policy = %v, want permission_denied", err)
	}
}

// Mount serves the management API on the product's host, behind the
// product's authenticator.
func TestEmbeddedMount(t *testing.T) {
	lk, _ := start(t, open(t))
	mux := http.NewServeMux()
	lk.Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	roles := latchkeyv1connect.NewRoleServiceClient(ts.Client(), ts.URL)
	list := func(token string) error {
		req := connect.NewRequest(&latchkeyv1.ListRolesRequest{Tenant: "acme"})
		req.Header().Set("Authorization", "Bearer "+token)
		_, err := roles.ListRoles(t.Context(), req)
		return err
	}
	if err := list("derek"); err != nil {
		t.Errorf("derek listing roles: %v", err)
	}
	if err := list("nobody"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("an unknown token = %v, want unauthenticated", err)
	}
	if err := list("ivan"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("initech's ivan listing acme's roles = %v, want permission_denied", err)
	}
	// The product's own identity never arrives over the network.
	for _, token := range []string{"filament", "tenant-filament"} {
		req := connect.NewRequest(&latchkeyv1.EnsureTenantRequest{Tenant: "evil"})
		req.Header().Set("Authorization", "Bearer "+token)
		_, err := latchkeyv1connect.NewTenantServiceClient(ts.Client(), ts.URL).EnsureTenant(t.Context(), req)
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("%s provisioning a tenant over Mount = %v, want unauthenticated", token, err)
		}
	}

	// The product's own writes are audited as service:<domain>.
	req := connect.NewRequest(&latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Actor: "service:filament"})
	req.Header().Set("Authorization", "Bearer derek")
	resp, err := latchkeyv1connect.NewAuditServiceClient(ts.Client(), ts.URL).ListAuditEntries(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Msg.GetEntries()) == 0 {
		t.Error("provisioning acme was not audited as service:filament")
	}
}

// New refuses a store whose schema is behind, since the product migrates it
// in its own step.
func TestNewRefusesASchemaBehind(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	_, err = embedded.New(t.Context(), store, "filament", tokens{})
	if !errors.Is(err, datastore.ErrSchemaBehind) {
		t.Errorf("err = %v, want ErrSchemaBehind", err)
	}
}

// New refuses a nil authenticator at startup, rather than on the first
// mounted call.
func TestNewRefusesNoAuthenticator(t *testing.T) {
	if _, err := embedded.New(t.Context(), open(t), "filament", nil); err == nil {
		t.Error("New accepted a nil authenticator")
	}
}

// WithDBRole records the product's Postgres role for its domain at startup,
// audited as configuration.
func TestWithDBRoleIsRecorded(t *testing.T) {
	store := open(t)
	if _, err := embedded.New(t.Context(), store, "filament", tokens{}, embedded.WithDBRole("filament_app")); err != nil {
		t.Fatal(err)
	}
	entries, _, err := store.ListInstanceAudit(t.Context(), datastore.AuditFilter{Entity: "domain"}, datastore.Page{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	names := func(payload []byte) bool { return strings.Contains(string(payload), `"db_role":"filament_app"`) }
	if !slices.ContainsFunc(entries, func(e datastore.AuditEntry) bool {
		return e.Operation == "domain.db_role" && e.Actor == "config" && names(e.After)
	}) {
		t.Fatalf("no domain.db_role entry setting filament_app by config in %+v", entries)
	}

	// Starting again without the option clears the role.
	if _, err := embedded.New(t.Context(), store, "filament", tokens{}); err != nil {
		t.Fatal(err)
	}
	entries, _, err = store.ListInstanceAudit(t.Context(), datastore.AuditFilter{Entity: "domain"}, datastore.Page{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if e := entries[0]; e.Operation != "domain.db_role" || !names(e.Before) || strings.Contains(string(e.After), "db_role") {
		t.Errorf("newest entry = %s %s -> %s, want filament_app cleared", e.Operation, e.Before, e.After)
	}
}
