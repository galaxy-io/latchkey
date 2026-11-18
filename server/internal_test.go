package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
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

// A poll whose query hangs gives up after refreshTimeout, so the next poll
// still runs and the replica can confirm again once the database answers.
func TestPollSurvivesAHungQuery(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	hung := &hangingRevisions{Store: store}
	s, err := New(t.Context(), hung, noCallers{}, Authority{})
	if err != nil {
		t.Fatal(err)
	}
	s.pollInterval, s.refreshTimeout = 10*time.Millisecond, 20*time.Millisecond
	ctx, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	s.poll(ctx)
	if n := hung.calls.Load(); n < 3 {
		t.Errorf("%d polls in 300ms with each hung query cut at 20ms; a hung poll blocked the rest", n)
	}
}

// One tenant that cannot reload goes unavailable on its own; another tenant
// on the same replica keeps answering.
func TestOneBrokenTenantStaysContained(t *testing.T) {
	ctx := t.Context()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	filament := engine.Subject{Type: engine.Service, ID: "filament"}
	if _, err := store.WriteInstance(ctx, datastore.Actor{ID: "test"}, func(tx datastore.InstanceTx) error {
		if err := tx.SetDomainOwners(ctx, map[string]engine.Subject{"filament": filament}); err != nil {
			return err
		}
		_, _, err := tx.RegisterDomain(ctx, datastore.DomainSpec{
			Name: "filament", Version: "1.0.0", Kinds: []engine.Kind{{Name: "filament.pipeline", Actions: []engine.Action{engine.Read}}},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"acme", "globex"} {
		if _, _, err := store.EnsureTenant(ctx, id, nil, datastore.Actor{ID: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	broken := &brokenTenant{Store: store, tenant: "acme"}
	s, err := New(ctx, broken, noCallers{}, Authority{Owners: map[string]engine.Subject{"filament": filament}}, WithMaxStaleness(300*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	s.pollInterval = 20 * time.Millisecond
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.Run(runCtx) }()
	t.Cleanup(func() { stop(); <-done })

	// acme cannot be loaded from now on, and then changes. Failing first
	// means no poll can load the change before the failure starts.
	broken.fail.Store(true)
	if _, err := store.WriteTenant(ctx, "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(ctx, "ops")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)

	owner := context.WithValue(ctx, callerKey{}, identity.Caller{Subject: filament})
	check := func(tenant string) error {
		_, err := authorizationService{s}.Check(owner, connect.NewRequest(&latchkeyv1.CheckRequest{
			Tenant: tenant, Subject: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "alice"},
			Kind: "filament.pipeline", Action: latchkeyv1.Action_ACTION_READ,
		}))
		return err
	}
	if err := check("acme"); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("acme: %v, want unavailable", err)
	}
	if err := check("globex"); err != nil {
		t.Errorf("globex: %v, want an answer", err)
	}
}

// brokenTenant fails every load of one tenant once fail is set.
type brokenTenant struct {
	Store
	tenant string
	fail   atomic.Bool
}

func (b *brokenTenant) LoadTenant(ctx context.Context, id string) (*engine.Tenant, error) {
	if b.fail.Load() && id == b.tenant {
		return nil, errors.New("load failed")
	}
	return b.Store.LoadTenant(ctx, id)
}

// With the database down, a check that needs a read gives up after the
// revision wait with Unavailable, retryable, rather than a final answer.
// That holds for a tenant this replica has never loaded too.
func TestDatabaseDownIsUnavailable(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	down := &downRevisions{Store: store}
	filament := engine.Subject{Type: engine.Service, ID: "filament"}
	s, err := New(t.Context(), down, noCallers{}, Authority{Owners: map[string]engine.Subject{"filament": filament}})
	if err != nil {
		t.Fatal(err)
	}
	down.down.Store(true)
	owner := context.WithValue(t.Context(), callerKey{}, identity.Caller{Subject: filament})
	start := time.Now()
	_, err = authorizationService{s}.Check(owner, connect.NewRequest(&latchkeyv1.CheckRequest{
		Tenant: "initech", Subject: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "alice"},
		Kind: "filament.pipeline", Action: latchkeyv1.Action_ACTION_READ,
	}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("err = %v, want unavailable", err)
	}
	if waited := time.Since(start); waited < revisionWait-200*time.Millisecond || waited > revisionWait+time.Second {
		t.Errorf("gave up after %v, want about %v", waited, revisionWait)
	}
}

// downRevisions fails Revisions once down is set.
type downRevisions struct {
	Store
	down atomic.Bool
}

func (d *downRevisions) Revisions(ctx context.Context, ids []string) (datastore.Revisions, error) {
	if d.down.Load() {
		return datastore.Revisions{}, errors.New("database down")
	}
	return d.Store.Revisions(ctx, ids)
}

// hangingRevisions never answers Revisions until its context ends.
type hangingRevisions struct {
	Store
	calls atomic.Int32
}

func (h *hangingRevisions) Revisions(ctx context.Context, _ []string) (datastore.Revisions, error) {
	h.calls.Add(1)
	<-ctx.Done()
	return datastore.Revisions{}, ctx.Err()
}

type noCallers struct{}

func (noCallers) Authenticate(context.Context, http.Header) (identity.Caller, error) {
	return identity.Caller{}, errors.New("no callers")
}
