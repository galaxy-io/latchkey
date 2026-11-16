package snapshot

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Tenant ids are UUIDs, as the store returns them in canonical form.
const (
	acme   = "aaaaaaaa-0000-0000-0000-000000000001"
	globex = "aaaaaaaa-0000-0000-0000-000000000002"
)

// fakeReader serves its tenants and kinds the way a store would. Setting
// fail makes every read fail; setting block makes LoadSnapshot read its
// copy, then wait for the channel to close before returning it.
type fakeReader struct {
	mu      sync.Mutex
	tenants map[string]*engine.Tenant
	kinds   map[string]engine.Kind
	inst    uint64
	fail    error
	block   chan struct{}
	reading chan struct{} // closed once a blocked LoadSnapshot has read
}

func (f *fakeReader) LoadSnapshot(context.Context) (*engine.Snapshot, error) {
	f.mu.Lock()
	snap := &engine.Snapshot{Kinds: f.kinds, Tenants: map[string]*engine.Tenant{}, InstanceRevision: f.inst}
	for id, t := range f.tenants {
		c := *t
		snap.Tenants[id] = &c
	}
	block, fail := f.block, f.fail
	f.mu.Unlock()
	if block != nil {
		close(f.reading)
		<-block
	}
	return snap, fail
}

func (f *fakeReader) LoadTenant(_ context.Context, id string) (*engine.Tenant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	t, ok := f.tenants[id]
	if !ok {
		return nil, datastore.ErrTenantNotProvisioned
	}
	c := *t
	return &c, nil
}

func (f *fakeReader) LoadKinds(context.Context) (map[string]engine.Kind, uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.kinds, f.inst, f.fail
}

func (f *fakeReader) Revisions(context.Context, []string) (datastore.Revisions, error) {
	return datastore.Revisions{}, nil
}

func (f *fakeReader) set(id string, rev uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tenants[id] = &engine.Tenant{ID: id, Revision: rev}
}

func newReader() *fakeReader {
	return &fakeReader{
		tenants: map[string]*engine.Tenant{
			acme:   {ID: acme, Revision: 3},
			globex: {ID: globex, Revision: 7},
		},
		kinds: map[string]engine.Kind{"filament.pipeline": {Name: "filament.pipeline"}},
		inst:  2,
	}
}

func loaded(t *testing.T) (*Holder, *fakeReader) {
	t.Helper()
	r := newReader()
	h := New(r)
	if err := h.ReloadTenant(t.Context(), acme); !errors.Is(err, ErrNotLoaded) {
		t.Fatalf("reload before load = %v, want ErrNotLoaded", err)
	}
	if err := h.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return h, r
}

func TestReloadTenantSwapsOneTenant(t *testing.T) {
	h, r := loaded(t)
	before := h.Current()
	r.set(acme, 4)

	if err := h.ReloadTenant(t.Context(), acme); err != nil {
		t.Fatal(err)
	}
	after := h.Current()
	if after.Tenants[acme].Revision != 4 {
		t.Errorf("acme revision = %d, want 4", after.Tenants[acme].Revision)
	}
	if before.Tenants[acme].Revision != 3 {
		t.Error("the published snapshot changed; reloads must build a new one")
	}
	if after.Tenants[globex] != before.Tenants[globex] {
		t.Error("an untouched tenant was copied instead of shared")
	}
}

func TestReloadTenantDropsDeprovisioned(t *testing.T) {
	h, r := loaded(t)
	delete(r.tenants, globex)
	if err := h.ReloadTenant(t.Context(), globex); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.Current().Tenants[globex]; ok {
		t.Error("a tenant that is no longer provisioned is still served")
	}
	// Dropping a tenant the snapshot does not hold changes nothing.
	before := h.Current()
	if err := h.ReloadTenant(t.Context(), "aaaaaaaa-0000-0000-0000-00000000ffff"); err != nil {
		t.Fatal(err)
	}
	if h.Current() != before {
		t.Error("a reload that changed nothing published a new snapshot")
	}
}

func TestReadErrorKeepsSnapshot(t *testing.T) {
	h, r := loaded(t)
	before := h.Current()
	r.fail = errors.New("database down")
	if err := h.ReloadTenant(t.Context(), acme); err == nil {
		t.Error("ReloadTenant hid a read error")
	}
	if err := h.ReloadKinds(t.Context()); err == nil {
		t.Error("ReloadKinds hid a read error")
	}
	if err := h.Load(t.Context()); err == nil {
		t.Error("Load hid a read error")
	}
	if h.Current() != before {
		t.Error("a failed read replaced the snapshot")
	}
}

func TestReloadKinds(t *testing.T) {
	h, r := loaded(t)
	r.kinds = map[string]engine.Kind{"filament.run": {Name: "filament.run"}}
	r.inst = 3
	if err := h.ReloadKinds(t.Context()); err != nil {
		t.Fatal(err)
	}
	cur := h.Current()
	if _, ok := cur.Kinds["filament.run"]; !ok || cur.InstanceRevision != 3 {
		t.Errorf("kinds not swapped: %+v rev %d", cur.Kinds, cur.InstanceRevision)
	}
}

// A full load that read before a tenant changed must not replace the
// reload that came after it, or revoked access would come back.
func TestReloadDuringLoadIsNotLost(t *testing.T) {
	h, r := loaded(t)
	r.block = make(chan struct{})
	r.reading = make(chan struct{})

	loadDone := make(chan error)
	go func() { loadDone <- h.Load(context.Background()) }()
	<-r.reading // the load has read acme at revision 3

	r.set(acme, 4)
	reloadDone := make(chan error)
	go func() { reloadDone <- h.ReloadTenant(context.Background(), acme) }()

	// The reload must wait for the load rather than finish under it.
	select {
	case err := <-reloadDone:
		t.Fatalf("reload finished during a load (err %v)", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(r.block)
	if err := <-loadDone; err != nil {
		t.Fatal(err)
	}
	if err := <-reloadDone; err != nil {
		t.Fatal(err)
	}
	if got := h.Current().Tenants[acme].Revision; got != 4 {
		t.Errorf("acme revision = %d, want 4: the load's older read won", got)
	}
}

// A caller waiting behind a slow load gives up when its context ends,
// as a read-your-writes wait must.
func TestReloadWaitHonorsContext(t *testing.T) {
	h, r := loaded(t)
	r.block = make(chan struct{})
	r.reading = make(chan struct{})
	loadDone := make(chan error)
	go func() { loadDone <- h.Load(context.Background()) }()
	<-r.reading

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := h.ReloadTenant(ctx, acme); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ReloadTenant behind a stuck load = %v, want DeadlineExceeded", err)
	}
	close(r.block)
	if err := <-loadDone; err != nil {
		t.Fatal(err)
	}
}

// A deprovisioned tenant is dropped whatever form of its id the caller
// passes, because the holder keys by the canonical id.
func TestReloadTenantDropsByCanonicalID(t *testing.T) {
	for _, form := range []string{
		"AAAAAAAA-0000-0000-0000-000000000001",
		"{aaaaaaaa-0000-0000-0000-000000000001}",
		"urn:uuid:aaaaaaaa-0000-0000-0000-000000000001",
		"aaaaaaaa000000000000000000000001",
	} {
		r := newReader()
		r.tenants[acme] = &engine.Tenant{ID: acme, Revision: 1}
		h := New(r)
		if err := h.Load(t.Context()); err != nil {
			t.Fatal(err)
		}
		delete(r.tenants, acme)
		if err := h.ReloadTenant(t.Context(), form); err != nil {
			t.Fatal(err)
		}
		if _, ok := h.Current().Tenants[acme]; ok {
			t.Errorf("ReloadTenant(%q) did not drop the deprovisioned tenant", form)
		}
	}
}

// Reloads of different tenants at once must not lose each other's change.
// Run with -race.
func TestConcurrentReloads(t *testing.T) {
	h, r := loaded(t)
	r.set(acme, 10)
	r.set(globex, 20)
	var wg sync.WaitGroup
	for _, id := range []string{acme, globex, acme, globex} {
		wg.Go(func() {
			if err := h.ReloadTenant(context.Background(), id); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	cur := h.Current()
	if cur.Tenants[acme].Revision != 10 || cur.Tenants[globex].Revision != 20 {
		t.Errorf("revisions = acme %d, globex %d; want 10 and 20", cur.Tenants[acme].Revision, cur.Tenants[globex].Revision)
	}
}
