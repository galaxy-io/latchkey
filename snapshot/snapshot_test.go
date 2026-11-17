package snapshot

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Tenant ids are opaque: a UUID and an identity provider's organization id.
const (
	acme   = "aaaaaaaa-0000-0000-0000-000000000001"
	globex = "org_01HGLOBEX0000000000000000"
)

// fakeReader serves its tenants and kinds the way a store would. Setting
// fail makes every read fail; setting block makes LoadSnapshot read its
// copy, then wait for the channel to close before returning it.
type fakeReader struct {
	mu        sync.Mutex
	tenants   map[string]*engine.Tenant
	kinds     map[string]engine.Kind
	inst      uint64
	fail      error
	block     chan struct{}
	reading   chan struct{} // closed once a blocked LoadSnapshot has read
	revReads  int           // calls to Revisions
	tenantGet int           // calls to LoadTenant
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
	f.tenantGet++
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

func (f *fakeReader) Revisions(_ context.Context, ids []string) (datastore.Revisions, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revReads++
	if f.fail != nil {
		return datastore.Revisions{}, f.fail
	}
	revs := datastore.Revisions{Tenants: map[string]uint64{}, Instance: f.inst}
	for _, id := range ids {
		if t, ok := f.tenants[id]; ok {
			revs.Tenants[id] = t.Revision
		}
	}
	return revs, nil
}

// calls reports how often the holder has read revisions and tenants.
func (f *fakeReader) calls() (revisions, tenants int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revReads, f.tenantGet
}

func (f *fakeReader) setInstance(rev uint64, kinds map[string]engine.Kind) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inst, f.kinds = rev, kinds
}

func (f *fakeReader) failWith(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = err
}

func (f *fakeReader) drop(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.tenants, id)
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

// Refresh reloads only what moved, and shares the rest.
func TestRefresh(t *testing.T) {
	h, r := loaded(t)
	before := h.Current()
	r.set(acme, 4)
	r.drop(globex)
	r.setInstance(3, map[string]engine.Kind{"filament.run": {Name: "filament.run"}})

	if err := h.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	cur := h.Current()
	if cur.Tenants[acme].Revision != 4 {
		t.Errorf("acme revision = %d, want 4", cur.Tenants[acme].Revision)
	}
	if _, ok := cur.Tenants[globex]; ok {
		t.Error("a tenant no longer provisioned is still served")
	}
	if _, ok := cur.Kinds["filament.run"]; !ok || cur.InstanceRevision != 3 {
		t.Errorf("kinds = %v at %d, want filament.run at 3", cur.Kinds, cur.InstanceRevision)
	}
	if before.Tenants[acme].Revision != 3 {
		t.Error("the published snapshot changed")
	}

	// Nothing moved, so nothing is reloaded and nothing is published.
	_, loadsBefore := r.calls()
	same := h.Current()
	if err := h.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, loads := r.calls(); loads != loadsBefore || h.Current() != same {
		t.Error("a refresh with nothing to do reloaded a tenant")
	}
}

// Confirmed advances on every successful Load and Refresh, and only then.
func TestConfirmed(t *testing.T) {
	r := newReader()
	h := New(r)
	if !h.Confirmed().IsZero() {
		t.Error("confirmed before the first load")
	}
	if err := h.Refresh(t.Context()); !errors.Is(err, ErrNotLoaded) {
		t.Errorf("Refresh before Load = %v, want ErrNotLoaded", err)
	}
	start := time.Now()
	if err := h.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	loadedAt := h.Confirmed()
	if loadedAt.Before(start) {
		t.Errorf("Confirmed = %v, before the load began at %v", loadedAt, start)
	}
	// The monotonic reading survives, so the staleness limit ignores
	// wall-clock jumps. Time.String prints it as m=.
	if !strings.Contains(loadedAt.String(), "m=") {
		t.Errorf("Confirmed = %v lost its monotonic reading", loadedAt)
	}

	time.Sleep(time.Millisecond)
	if err := h.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	refreshed := h.Confirmed()
	if !refreshed.After(loadedAt) {
		t.Errorf("Confirmed = %v after a refresh, not past %v", refreshed, loadedAt)
	}

	r.failWith(errors.New("database down"))
	if err := h.Refresh(t.Context()); err == nil {
		t.Error("Refresh hid a read error")
	}
	if h.Confirmed() != refreshed {
		t.Error("a failed refresh moved Confirmed")
	}
}

// A refresh that read the revisions but failed to reload is not confirmed:
// the replica knows it is behind.
func TestRefreshFailedReloadIsNotConfirmed(t *testing.T) {
	h, r := loaded(t)
	confirmed := h.Confirmed()
	r.set(acme, 4)
	h.r = failingLoads{r}
	if err := h.Refresh(t.Context()); err == nil {
		t.Error("Refresh hid a reload error")
	}
	if h.Confirmed() != confirmed {
		t.Error("a refresh whose reload failed moved Confirmed")
	}
}

// failingLoads reads revisions but fails every tenant load.
type failingLoads struct{ *fakeReader }

func (failingLoads) LoadTenant(context.Context, string) (*engine.Tenant, error) {
	return nil, errors.New("load failed")
}

func TestAtLeast(t *testing.T) {
	t.Run("already there reads nothing", func(t *testing.T) {
		h, r := loaded(t)
		snap, err := h.AtLeast(t.Context(), acme, 3, 2)
		if err != nil || snap != h.Current() {
			t.Fatalf("AtLeast = %v, %v", snap, err)
		}
		if revs, _ := r.calls(); revs != 0 {
			t.Errorf("read revisions %d times for a snapshot already there", revs)
		}
	})

	t.Run("behind catches up at once", func(t *testing.T) {
		h, r := loaded(t)
		r.set(acme, 5)
		snap, err := h.AtLeast(t.Context(), acme, 5, 0)
		if err != nil || snap.Tenants[acme].Revision != 5 {
			t.Fatalf("AtLeast = %v, %v; want acme at 5", snap, err)
		}
	})

	t.Run("waits for the database", func(t *testing.T) {
		h, r := loaded(t)
		go func() {
			time.Sleep(3 * retryInterval / 2)
			r.set(acme, 6)
		}()
		snap, err := h.AtLeast(t.Context(), acme, 6, 0)
		if err != nil || snap.Tenants[acme].Revision != 6 {
			t.Fatalf("AtLeast = %v, %v; want acme at 6", snap, err)
		}
	})

	t.Run("instance revision", func(t *testing.T) {
		h, r := loaded(t)
		r.setInstance(4, map[string]engine.Kind{"filament.run": {Name: "filament.run"}})
		snap, err := h.AtLeast(t.Context(), acme, 0, 4)
		if err != nil || snap.InstanceRevision != 4 {
			t.Fatalf("AtLeast = %v, %v; want instance at 4", snap, err)
		}
	})

	t.Run("times out with the newest snapshot", func(t *testing.T) {
		h, _ := loaded(t)
		ctx, cancel := context.WithTimeout(t.Context(), 3*retryInterval)
		defer cancel()
		snap, err := h.AtLeast(ctx, acme, 99, 0)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want DeadlineExceeded", err)
		}
		if snap == nil || snap.Tenants[acme].Revision != 3 {
			t.Errorf("snapshot = %v, want the current one", snap)
		}
	})

	t.Run("finds a tenant provisioned elsewhere", func(t *testing.T) {
		h, r := loaded(t)
		const initech = "org_01HINITECH"
		r.set(initech, 1)
		snap, err := h.AtLeast(t.Context(), initech, 0, 0)
		if err != nil || snap.Tenants[initech] == nil {
			t.Fatalf("AtLeast = %v, %v; want initech loaded", snap, err)
		}
	})

	t.Run("an unknown tenant is not an error", func(t *testing.T) {
		h, r := loaded(t)
		snap, err := h.AtLeast(t.Context(), "nobody", 0, 0)
		if err != nil || snap.Tenants["nobody"] != nil {
			t.Fatalf("AtLeast = %v, %v; want the snapshot without it", snap, err)
		}
		if revs, _ := r.calls(); revs != 1 {
			t.Errorf("read revisions %d times, want once", revs)
		}
	})

	t.Run("an unknown tenant ends a revision wait", func(t *testing.T) {
		h, _ := loaded(t)
		start := time.Now()
		if _, err := h.AtLeast(t.Context(), "nobody", 5, 0); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(start); waited >= retryInterval {
			t.Errorf("waited %v for a tenant the database lacks", waited)
		}
	})

	t.Run("a database error ends the wait", func(t *testing.T) {
		h, r := loaded(t)
		r.failWith(errors.New("database down"))
		snap, err := h.AtLeast(t.Context(), acme, 99, 0)
		if err == nil || snap == nil {
			t.Fatalf("AtLeast = %v, %v; want the current snapshot and the error", snap, err)
		}
	})
}
