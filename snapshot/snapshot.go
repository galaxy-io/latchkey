// Package snapshot holds the policy every check evaluates against. Checks
// read the current snapshot without locking. A reload builds a new snapshot
// and swaps it in whole, so a check never sees half a reload, and a
// published snapshot is never changed.
//
// The snapshot keeps up with the database through revisions. Refresh
// compares every revision in one read and reloads what is behind, and
// AtLeast waits for one tenant to reach a revision a caller wrote.
package snapshot

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// ErrNotLoaded means Load has not succeeded yet. The replica is not ready.
var ErrNotLoaded = errors.New("snapshot: not loaded")

// retryInterval paces AtLeast while the database is still behind the
// revision it waits for.
const retryInterval = 100 * time.Millisecond

// Holder keeps the current snapshot.
type Holder struct {
	r   datastore.Reader
	cur atomic.Pointer[engine.Snapshot]
	// confirmed is when the whole snapshot was last known current. It keeps
	// time.Now's monotonic reading, so its age ignores wall-clock changes,
	// and it only moves forward. Nil before the first Load.
	confirmed atomic.Pointer[time.Time]
	// turn runs loads and reloads one at a time, each from its read to its
	// swap. Database revisions only go up, so each read is at least as new
	// as the one before it, and an older read can never replace a newer one.
	// It is a semaphore rather than a mutex so a caller waiting for its turn
	// gives up when its context ends. Checks never take it.
	turn *semaphore.Weighted
}

// New returns an empty Holder that reads from r.
func New(r datastore.Reader) *Holder { return &Holder{r: r, turn: semaphore.NewWeighted(1)} }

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
	h.cur.Store(snap)
	h.confirm(started)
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
	if err := h.turn.Acquire(ctx, 1); err != nil {
		return err
	}
	defer h.turn.Release(1)
	cur := h.Current()
	if cur == nil {
		return ErrNotLoaded
	}
	tenant, err := h.r.LoadTenant(ctx, tenantID)
	if err != nil && !errors.Is(err, datastore.ErrTenantNotProvisioned) {
		return fmt.Errorf("snapshot: reload %s: %w", tenantID, err)
	}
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
	h.cur.Store(&next)
	return nil
}

// ReloadKinds reads the shared kinds and the instance revision and swaps
// them in. On error the current snapshot stays.
func (h *Holder) ReloadKinds(ctx context.Context) error {
	if err := h.turn.Acquire(ctx, 1); err != nil {
		return err
	}
	defer h.turn.Release(1)
	cur := h.Current()
	if cur == nil {
		return ErrNotLoaded
	}
	kinds, rev, err := h.r.LoadKinds(ctx)
	if err != nil {
		return fmt.Errorf("snapshot: reload kinds: %w", err)
	}
	next := *cur
	next.Kinds = kinds
	next.InstanceRevision = rev
	h.cur.Store(&next)
	return nil
}

// Refresh brings the whole snapshot up to the database. One read gets the
// revision of every tenant the snapshot holds and of the instance, and only
// what is behind is reloaded. On success Confirmed moves to when the read
// began. A failed Refresh leaves Confirmed alone, so a replica cut off from
// the database can tell how long it has been.
func (h *Holder) Refresh(ctx context.Context) error {
	cur := h.Current()
	if cur == nil {
		return ErrNotLoaded
	}
	started := time.Now()
	if _, err := h.catchUp(ctx, slices.Collect(maps.Keys(cur.Tenants))); err != nil {
		return err
	}
	h.confirm(started)
	return nil
}

// Confirmed is when the whole snapshot was last known current: the start of
// the last successful Load or Refresh. It is zero before the first Load.
func (h *Holder) Confirmed() time.Time {
	if t := h.confirmed.Load(); t != nil {
		return *t
	}
	return time.Time{}
}

// AtLeast returns a snapshot in which tenant is at revision rev or later
// and the instance at instanceRev or later, for a caller that needs to read
// its own write. A zero revision asks for nothing. A tenant the snapshot
// lacks is looked up, so one provisioned through another replica is found.
//
// While the snapshot is behind, AtLeast reads the revisions and reloads
// what moved, every retryInterval, until it is caught up or ctx ends. It
// always returns the newest snapshot it has, with ctx's error if the wait
// ended first or the read's if the database failed. A tenant the database
// does not hold either ends the wait at once, whatever rev asked for: the
// snapshot comes back without it, and no error.
func (h *Holder) AtLeast(ctx context.Context, tenant string, rev, instanceRev uint64) (*engine.Snapshot, error) {
	cur := h.Current()
	if cur == nil {
		return nil, ErrNotLoaded
	}
	caughtUp := func(s *engine.Snapshot) bool {
		t, held := s.Tenants[tenant]
		return held && t.Revision >= rev && s.InstanceRevision >= instanceRev
	}
	for !caughtUp(cur) {
		revs, err := h.catchUp(ctx, []string{tenant})
		cur = h.Current()
		if err != nil {
			return cur, err
		}
		// The database lacks the tenant, so waiting cannot help. Another
		// request may have provisioned and loaded it since the read, so the
		// snapshot must lack it too.
		_, provisioned := revs.Tenants[tenant]
		if _, held := cur.Tenants[tenant]; !provisioned && !held && cur.InstanceRevision >= instanceRev {
			return cur, nil
		}
		if caughtUp(cur) {
			break
		}
		select {
		case <-ctx.Done():
			// Another request may have caught the snapshot up meanwhile.
			return h.Current(), ctx.Err()
		case <-time.After(retryInterval):
		}
	}
	return cur, nil
}

// catchUp reads the revisions of tenants and of the instance, and reloads
// each one the snapshot is behind on or holds wrongly: a tenant newly
// provisioned, or one no longer provisioned. It returns what it read.
func (h *Holder) catchUp(ctx context.Context, tenants []string) (datastore.Revisions, error) {
	revs, err := h.r.Revisions(ctx, tenants)
	if err != nil {
		return datastore.Revisions{}, fmt.Errorf("snapshot: read revisions: %w", err)
	}
	cur := h.Current()
	if revs.Instance > cur.InstanceRevision {
		if err := h.ReloadKinds(ctx); err != nil {
			return datastore.Revisions{}, err
		}
	}
	for _, id := range tenants {
		held, inSnapshot := cur.Tenants[id]
		rev, inDatabase := revs.Tenants[id]
		if inSnapshot == inDatabase && (!inDatabase || rev <= held.Revision) {
			continue
		}
		if err := h.ReloadTenant(ctx, id); err != nil {
			return datastore.Revisions{}, err
		}
	}
	return revs, nil
}

// confirm moves Confirmed to t, unless it is already later. Both come from
// time.Now, so the comparison uses their monotonic readings.
func (h *Holder) confirm(t time.Time) {
	for {
		old := h.confirmed.Load()
		if (old != nil && !t.After(*old)) || h.confirmed.CompareAndSwap(old, &t) {
			return
		}
	}
}
