// Package snapshot holds the policy every check evaluates against. Checks
// read the current snapshot without locking. A reload builds a new snapshot
// and swaps it in whole, so a check never sees half a reload, and a
// published snapshot is never changed.
//
// The snapshot keeps up with the database through revisions. Refresh
// compares every revision in one read and reloads what is behind, and
// AtLeast brings one tenant up for a caller that needs its own write. Every
// successful read records when that tenant, or the shared kinds, were last
// known current, so one tenant that cannot load never makes the others look
// stale.
package snapshot

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// ErrNotLoaded means Load has not succeeded yet. The replica is not ready.
var ErrNotLoaded = errors.New("snapshot: not loaded")

// retryInterval is AtLeast's first pause after a failed read. Each pause
// doubles, up to maxRetryInterval, so a database that is down costs a
// handful of reads per waiting caller, not one every retryInterval.
const (
	retryInterval    = 100 * time.Millisecond
	maxRetryInterval = time.Second
)

// Holder keeps the current snapshot.
type Holder struct {
	r   datastore.Reader
	cur atomic.Pointer[engine.Snapshot]
	// kindsConfirmed is when the shared kinds were last known current. Like
	// every confirmation it keeps time.Now's monotonic reading, so its age
	// ignores wall-clock changes, and it only moves forward. Nil before the
	// first Load.
	kindsConfirmed atomic.Pointer[time.Time]
	// tenantConfirmed maps a tenant id to when its policy was last known
	// current, as a *time.Time. It holds one entry per tenant the snapshot
	// holds: a tenant dropped from the snapshot is removed.
	//
	// A confirmation is recorded only for policy already published. A caller
	// that reads Confirmed and then Current therefore gets a snapshot at
	// least as new as the policy the confirmation vouches for.
	tenantConfirmed sync.Map
	// turn runs loads and reloads one at a time, each from its read to its
	// swap. Database revisions only go up, so each read is at least as new
	// as the one before it, and an older read can never replace a newer one.
	// It is a semaphore rather than a mutex so a caller waiting for its turn
	// gives up when its context ends. Checks never take it.
	turn *semaphore.Weighted
	// observe is told of every load that succeeded.
	observe func(scope string, took time.Duration)
}

// The scopes a reload observer is told of: everything, one tenant, or the
// shared kinds.
const (
	ScopeFull   = "full"
	ScopeTenant = "tenant"
	ScopeKinds  = "kinds"
)

// Option configures a Holder.
type Option func(*Holder)

// WithReloadObserver has observe called after every load that succeeded,
// with its scope and how long the read took. It runs inside the load, so it
// must be quick.
func WithReloadObserver(observe func(scope string, took time.Duration)) Option {
	return func(h *Holder) { h.observe = observe }
}

// New returns an empty Holder that reads from r.
func New(r datastore.Reader, opts ...Option) *Holder {
	h := &Holder{r: r, turn: semaphore.NewWeighted(1), observe: func(string, time.Duration) {}}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Load reads the full snapshot and replaces the current one. On error the
// current snapshot stays.
func (h *Holder) Load(ctx context.Context) error {
	if err := h.turn.Acquire(ctx, 1); err != nil {
		return err
	}
	defer h.turn.Release(1)
	started := time.Now()
	snap, err := h.r.LoadSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("snapshot: load: %w", err)
	}
	h.observe(ScopeFull, time.Since(started))
	// Publish, then confirm: see tenantConfirmed.
	h.cur.Store(snap)
	for id := range snap.Tenants {
		h.confirmTenant(id, started)
	}
	confirm(&h.kindsConfirmed, started)
	return nil
}

// Current returns the snapshot checks evaluate against, or nil before the
// first Load.
func (h *Holder) Current() *engine.Snapshot { return h.cur.Load() }

// ReloadTenant reads one tenant and swaps it in, sharing every other tenant.
// A tenant that is no longer provisioned is dropped. A reload that arrives
// during Load waits for it, then reads again, unless ctx ends first. On
// error the current snapshot stays.
func (h *Holder) ReloadTenant(ctx context.Context, tenantID string) error {
	return h.reloadTenant(ctx, tenantID, nil)
}

// reloadTenant is ReloadTenant, skipped when done reports, once this reload
// has its turn, that another one has already brought the snapshot far
// enough. Callers waiting on the same write then share one load.
func (h *Holder) reloadTenant(ctx context.Context, tenantID string, done func(*engine.Snapshot) bool) error {
	if err := h.turn.Acquire(ctx, 1); err != nil {
		return err
	}
	defer h.turn.Release(1)
	cur := h.Current()
	if cur == nil {
		return ErrNotLoaded
	}
	if done != nil && done(cur) {
		return nil
	}
	started := time.Now()
	tenant, err := h.r.LoadTenant(ctx, tenantID)
	if err != nil && !errors.Is(err, datastore.ErrTenantNotProvisioned) {
		return fmt.Errorf("snapshot: reload %s: %w", tenantID, err)
	}
	h.observe(ScopeTenant, time.Since(started))
	if _, had := cur.Tenants[tenantID]; tenant == nil && !had {
		return nil // nothing to drop
	}
	next := *cur
	next.Tenants = maps.Clone(cur.Tenants)
	if tenant == nil {
		delete(next.Tenants, tenantID)
	} else {
		next.Tenants[tenant.ID] = tenant
	}
	// Publish, then confirm or forget: see tenantConfirmed. A tenant held
	// for a moment without an entry has the kinds' confirmation.
	h.cur.Store(&next)
	if tenant == nil {
		h.tenantConfirmed.Delete(tenantID)
	} else {
		h.confirmTenant(tenantID, started)
	}
	return nil
}

// ReloadKinds reads the shared kinds and the instance revision and swaps
// them in. On error the current snapshot stays.
func (h *Holder) ReloadKinds(ctx context.Context) error {
	return h.reloadKinds(ctx, nil)
}

// reloadKinds is ReloadKinds, skipped like reloadTenant.
func (h *Holder) reloadKinds(ctx context.Context, done func(*engine.Snapshot) bool) error {
	if err := h.turn.Acquire(ctx, 1); err != nil {
		return err
	}
	defer h.turn.Release(1)
	cur := h.Current()
	if cur == nil {
		return ErrNotLoaded
	}
	if done != nil && done(cur) {
		return nil
	}
	started := time.Now()
	kinds, rev, err := h.r.LoadKinds(ctx)
	if err != nil {
		return fmt.Errorf("snapshot: reload kinds: %w", err)
	}
	h.observe(ScopeKinds, time.Since(started))
	next := *cur
	next.Kinds = kinds
	next.InstanceRevision = rev
	h.cur.Store(&next)
	confirm(&h.kindsConfirmed, started)
	return nil
}

// Refresh brings the whole snapshot up to the database. One read gets the
// revision of every tenant the snapshot holds and of the instance, and only
// what is behind is reloaded. Everything read or reloaded is confirmed as of
// the read. A tenant whose reload fails keeps its older confirmation and
// does not stop the others, and the error names it.
func (h *Holder) Refresh(ctx context.Context) error {
	cur := h.Current()
	if cur == nil {
		return ErrNotLoaded
	}
	return h.catchUp(ctx, slices.Collect(maps.Keys(cur.Tenants)))
}

// CatchUp reads the revisions of tenants and of the instance once, and
// reloads each one the snapshot is behind on or holds wrongly, as Refresh
// does for every tenant held. It does not retry.
func (h *Holder) CatchUp(ctx context.Context, tenants ...string) error {
	if h.Current() == nil {
		return ErrNotLoaded
	}
	return h.catchUp(ctx, tenants)
}

// Confirmed is when tenant's policy and the shared kinds were last both
// known current: the earlier of the two. For a tenant the snapshot does not
// hold it is the kinds' alone. It is zero before the first Load.
func (h *Holder) Confirmed(tenant string) time.Time {
	kinds, cur := h.kindsConfirmed.Load(), h.Current()
	if kinds == nil || cur == nil {
		return time.Time{}
	}
	if _, held := cur.Tenants[tenant]; !held {
		return *kinds
	}
	// A held tenant without an entry is one being published or dropped
	// this instant.
	v, ok := h.tenantConfirmed.Load(tenant)
	if !ok {
		return *kinds
	}
	if t := *v.(*time.Time); t.Before(*kinds) {
		return t
	}
	return *kinds
}

// AtLeast brings tenant up to the database, for a caller that needs to read
// its own write at revision rev, or a kind at instanceRev. A zero revision
// asks for nothing. A tenant the snapshot lacks is looked up, so one
// provisioned through another replica is found.
//
// A write's revision is committed before its caller learns it, so one
// successful read either reaches it or never will. AtLeast therefore reads
// once and returns the newest snapshot, which the caller compares with rev
// and instanceRev. Only failed reads are retried, backing off from
// retryInterval until ctx ends. A wait whose reads fail also ends, with no
// error, as soon as another caller's read publishes the revisions asked
// for. Otherwise the error is set only when no read succeeded.
func (h *Holder) AtLeast(ctx context.Context, tenant string, rev, instanceRev uint64) (*engine.Snapshot, error) {
	cur := h.Current()
	if cur == nil {
		return nil, ErrNotLoaded
	}
	reached := func(s *engine.Snapshot) bool {
		t, held := s.Tenants[tenant]
		return held && t.Revision >= rev && s.InstanceRevision >= instanceRev
	}
	if reached(cur) {
		return cur, nil
	}
	pause := retryInterval
	for {
		err := h.catchUp(ctx, []string{tenant})
		if cur := h.Current(); err == nil || reached(cur) {
			return cur, nil
		}
		select {
		case <-ctx.Done():
			return h.Current(), fmt.Errorf("%w: %w", ctx.Err(), err)
		case <-time.After(pause):
		}
		pause = min(2*pause, maxRetryInterval)
	}
}

// catchUp reads the revisions of tenants and of the instance, and reloads
// each one the snapshot is behind on or holds wrongly: a tenant newly
// provisioned, or one no longer provisioned. What the read found current is
// confirmed as of the read, and what was reloaded as of its reload. A
// failure for one does not stop the rest; their errors come back joined.
func (h *Holder) catchUp(ctx context.Context, tenants []string) error {
	started := time.Now()
	revs, err := h.r.Revisions(ctx, tenants)
	if err != nil {
		return fmt.Errorf("snapshot: read revisions: %w", err)
	}
	cur := h.Current()
	var errs []error
	if revs.Instance > cur.InstanceRevision {
		reached := func(s *engine.Snapshot) bool { return s.InstanceRevision >= revs.Instance }
		if err := h.reloadKinds(ctx, reached); err != nil {
			errs = append(errs, err)
		}
	} else {
		confirm(&h.kindsConfirmed, started)
	}
	for _, id := range tenants {
		held, inSnapshot := cur.Tenants[id]
		rev, inDatabase := revs.Tenants[id]
		if inSnapshot == inDatabase && (!inDatabase || rev <= held.Revision) {
			// Confirm only a tenant still held, so a drop that raced this
			// read is not re-added.
			if _, still := h.Current().Tenants[id]; still {
				h.confirmTenant(id, started)
			}
			continue
		}
		reached := func(s *engine.Snapshot) bool {
			t, held := s.Tenants[id]
			return held == inDatabase && (!inDatabase || t.Revision >= rev)
		}
		if err := h.reloadTenant(ctx, id, reached); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// confirm moves p to t, unless it is already later. Times come from
// time.Now, so the comparison uses their monotonic readings.
func confirm(p *atomic.Pointer[time.Time], t time.Time) {
	for {
		old := p.Load()
		if (old != nil && !t.After(*old)) || p.CompareAndSwap(old, &t) {
			return
		}
	}
}

// confirmTenant is confirm for one tenant's entry in tenantConfirmed.
func (h *Holder) confirmTenant(id string, t time.Time) {
	for {
		old, loaded := h.tenantConfirmed.LoadOrStore(id, &t)
		if !loaded {
			return
		}
		prev := old.(*time.Time)
		if !t.After(*prev) || h.tenantConfirmed.CompareAndSwap(id, prev, &t) {
			return
		}
	}
}
