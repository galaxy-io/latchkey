package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

// Every action in the proto must convert, in both directions.
func TestActionsMatchProto(t *testing.T) {
	if got, want := len(actionFromProto), len(latchkeyv1.Action_name)-1; got != want {
		t.Fatalf("%d actions convert, the proto has %d; add the new one to actionFromProto", got, want)
	}
	for p, e := range actionFromProto {
		if !e.Valid() {
			t.Errorf("%v converts to %q, which the engine does not know", p, e)
		}
		if back := protoActions([]engine.Action{e}); !slices.Equal(back, []latchkeyv1.Action{p}) {
			t.Errorf("%q converts back to %v, want %v", e, back, p)
		}
	}
}

// Every subject and group source in the proto must have an engine source
// that converts to it.
func TestSourcesMatchProto(t *testing.T) {
	if got, want := len(subjectSourceToProto), len(latchkeyv1.SubjectSource_name)-1; got != want {
		t.Errorf("%d subject sources convert, the proto has %d", got, want)
	}
	if got, want := len(groupSourceToProto), len(latchkeyv1.GroupSource_name)-1; got != want {
		t.Errorf("%d group sources convert, the proto has %d", got, want)
	}
}

// Every RPC of every service Mount serves must have a rule. The guard
// denies one that has none, so this catches it before a caller does.
func TestEveryServedRPCHasARule(t *testing.T) {
	mux := http.NewServeMux()
	(&Server{}).Mount(mux)
	services := latchkeyv1.File_latchkey_v1_service_proto.Services()
	served := 0
	for i := range services.Len() {
		service := services.Get(i)
		prefix := "/" + string(service.FullName()) + "/"
		if _, pattern := mux.Handler(httptest.NewRequest(http.MethodPost, prefix+"Any", nil)); pattern != prefix {
			continue
		}
		served++
		for j := range service.Methods().Len() {
			if procedure := prefix + string(service.Methods().Get(j).Name()); rules[procedure] == nil {
				t.Errorf("%s is served with no rule", procedure)
			}
		}
	}
	if served == 0 {
		t.Fatal("Mount serves no service in service.proto")
	}
}

// A tenant the server provisions is in its snapshot before the call returns.
func TestEnsureTenantReloadsSnapshot(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, err := New(t.Context(), store, noCallers{}, Authority{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), callerKey{}, identity.Caller{Subject: engine.Subject{Type: engine.Service, ID: "ops"}})
	resp, err := tenantService{s}.EnsureTenant(ctx, connect.NewRequest(&latchkeyv1.EnsureTenantRequest{Tenant: "acme"}))
	if err != nil {
		t.Fatal(err)
	}
	tenant, ok := s.snap.Current().Tenants["acme"]
	if !ok || tenant.Revision != resp.Msg.GetRevision() {
		t.Errorf("snapshot tenant = %v, want acme at revision %d", tenant, resp.Msg.GetRevision())
	}
}

// A caller that hangs up just after its write commits still gets the write
// into the snapshot.
func TestReloadOutlivesTheCaller(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	hangUp := &cancelAfterWrite{Store: store}
	filament := engine.Subject{Type: engine.Service, ID: "filament"}
	s, err := New(t.Context(), hangUp, noCallers{}, Authority{Owners: map[string]engine.Subject{"filament": filament}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), callerKey{}, identity.Caller{Subject: filament}))
	hangUp.cancel = cancel
	resp, err := domainService{s}.RegisterDomain(ctx, connect.NewRequest(&latchkeyv1.RegisterDomainRequest{
		Domain: "filament", Version: "1.0.0",
		Kinds: []*latchkeyv1.Kind{{Name: "filament.pipeline", Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.snap.Current().InstanceRevision; got != resp.Msg.GetInstanceRevision() {
		t.Errorf("snapshot at instance revision %d, write returned %d", got, resp.Msg.GetInstanceRevision())
	}
}

// cancelAfterWrite cancels the request once an instance write commits.
type cancelAfterWrite struct {
	Store
	cancel context.CancelFunc
}

func (c *cancelAfterWrite) WriteInstance(ctx context.Context, actor datastore.Actor, fn func(datastore.InstanceTx) error) (uint64, error) {
	rev, err := c.Store.WriteInstance(ctx, actor, fn)
	if c.cancel != nil {
		c.cancel()
	}
	return rev, err
}

// A write made around this server, as through another replica, reaches its
// snapshot on the next poll.
func TestRunPicksUpOtherWrites(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	filament := engine.Subject{Type: engine.Service, ID: "filament"}
	s, err := New(t.Context(), store, noCallers{}, Authority{Owners: map[string]engine.Subject{"filament": filament}})
	if err != nil {
		t.Fatal(err)
	}
	s.pollInterval = 10 * time.Millisecond
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	t.Cleanup(func() { stop(); <-done })

	rev, err := store.WriteInstance(t.Context(), datastore.Actor{ID: "elsewhere"}, func(tx datastore.InstanceTx) error {
		_, _, err := tx.RegisterDomain(t.Context(), datastore.DomainSpec{
			Name: "filament", Version: "1.0.0",
			Kinds: []engine.Kind{{Name: "filament.pipeline", Actions: []engine.Action{engine.Read}}},
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for s.snap.Current().InstanceRevision < rev {
		if time.Now().After(deadline) {
			t.Fatalf("snapshot still at instance revision %d, want %d", s.snap.Current().InstanceRevision, rev)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := s.snap.Current().Kinds["filament.pipeline"]; !ok {
		t.Error("the polled snapshot lacks the kind written elsewhere")
	}
}

type noCallers struct{}

func (noCallers) Authenticate(context.Context, http.Header) (identity.Caller, error) {
	return identity.Caller{}, errors.New("no callers")
}

// newTestServer serves a fresh SQLite store holding the tenant acme, whose
// Admin is alice, and filament's pipeline kind.
func newTestServer(t *testing.T, authority Authority) *Server {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	filament := engine.Subject{Type: engine.Service, ID: "filament"}
	authority.Owners = map[string]engine.Subject{"filament": filament}
	s, err := New(t.Context(), store, noCallers{}, authority)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteInstance(t.Context(), datastore.Actor{ID: "test"}, func(tx datastore.InstanceTx) error {
		_, _, err := tx.RegisterDomain(t.Context(), datastore.DomainSpec{Name: "filament", Version: "1.0.0", Kinds: []engine.Kind{
			{Name: "filament.pipeline", Actions: []engine.Action{engine.Read}},
		}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureTenant(t.Context(), "acme", &engine.Subject{Type: engine.User, ID: "alice"}, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := s.snap.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func readCheck() *latchkeyv1.CheckRequest {
	return &latchkeyv1.CheckRequest{
		Tenant: "acme", Kind: "filament.pipeline", Action: latchkeyv1.Action_ACTION_READ,
		Subject: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "alice"},
	}
}

// A check whose revision never arrives is denied when the wait runs out,
// at the revisions the snapshot did reach. A batch denies every check.
func TestCheckRevisionTimeout(t *testing.T) {
	s := newTestServer(t, Authority{})
	s.revisionWait = 50 * time.Millisecond
	authz := authorizationService{s}
	want := s.snap.Current().Tenants["acme"].Revision
	for name, set := range map[string]func(*latchkeyv1.CheckRequest){
		"min_revision":          func(r *latchkeyv1.CheckRequest) { r.MinRevision = want + 100 },
		"min_instance_revision": func(r *latchkeyv1.CheckRequest) { r.MinInstanceRevision = 1000 },
	} {
		t.Run(name, func(t *testing.T) {
			req := readCheck()
			set(req)
			resp, err := authz.Check(t.Context(), connect.NewRequest(req))
			if err != nil {
				t.Fatal(err)
			}
			if got := resp.Msg; got.GetAllowed() || got.GetReason() != latchkeyv1.DenyReason_DENY_REASON_REVISION_TIMEOUT || got.GetRevision() != want {
				t.Errorf("check = %v, want a revision timeout at %d", got, want)
			}
			batch, err := authz.CheckBatch(t.Context(), connect.NewRequest(&latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{readCheck(), req}}))
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range batch.Msg.GetResults() {
				if r.GetAllowed() || r.GetReason() != latchkeyv1.DenyReason_DENY_REASON_REVISION_TIMEOUT {
					t.Errorf("batch result = %v, want a revision timeout", r)
				}
			}
		})
	}
	// The revision already reached needs no wait.
	req := readCheck()
	req.MinRevision = want
	if resp, err := authz.Check(t.Context(), connect.NewRequest(req)); err != nil || !resp.Msg.GetAllowed() {
		t.Errorf("check at the current revision = %v, %v", resp, err)
	}
}

// A snapshot that has gone unconfirmed too long answers nothing.
func TestStaleSnapshotIsUnavailable(t *testing.T) {
	s := newTestServer(t, Authority{})
	authz := authorizationService{s}
	if _, err := authz.Check(t.Context(), connect.NewRequest(readCheck())); err != nil {
		t.Fatalf("fresh snapshot: %v", err)
	}
	s.maxStaleness = time.Nanosecond
	time.Sleep(time.Millisecond)
	_, err := authz.Check(t.Context(), connect.NewRequest(readCheck()))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("check: code = %v, want unavailable", connect.CodeOf(err))
	}
	_, err = authz.CheckBatch(t.Context(), connect.NewRequest(&latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{readCheck()}}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("batch: code = %v, want unavailable", connect.CodeOf(err))
	}
	_, err = authz.ExplainAccess(t.Context(), connect.NewRequest(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: readCheck().GetSubject()}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("explain: code = %v, want unavailable", connect.CodeOf(err))
	}
	// A successful refresh confirms the snapshot again.
	s.maxStaleness = time.Minute
	if err := s.snap.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := authz.Check(t.Context(), connect.NewRequest(readCheck())); err != nil {
		t.Errorf("after a refresh: %v", err)
	}
}

// With no directory owner configured, DirectoryService accepts nobody.
func TestNoDirectoryOwner(t *testing.T) {
	mgmt := engine.Subject{Type: engine.Service, ID: "management"}
	if directoryOwner(&Server{}, call{caller: identity.Caller{Subject: mgmt}}) {
		t.Error("allowed with no directory owner configured")
	}
	if !directoryOwner(&Server{authority: Authority{DirectoryOwner: &mgmt}}, call{caller: identity.Caller{Subject: mgmt}}) {
		t.Error("the configured directory owner is refused")
	}
}
