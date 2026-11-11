// Package snapshot holds the policy every check evaluates against. Checks
// read the current snapshot without locking. A reload builds a new snapshot
// and swaps it in whole, so a check never sees half a reload, and a
// published snapshot is never changed.
package snapshot

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// ErrNotLoaded means Load has not succeeded yet. The replica is not ready.
var ErrNotLoaded = errors.New("snapshot: not loaded")

// Holder keeps the current snapshot.
type Holder struct {
	r   datastore.Reader
	cur atomic.Pointer[engine.Snapshot]
	// turn runs loads and reloads one at a time, each from its read to its
	// swap. Database revisions only go up, so each read is at least as new
	// as the one before it, and an older read can never replace a newer one.
	// It is a one-slot channel rather than a mutex so a caller waiting for
	// its turn gives up when its context ends. Checks never take it.
	turn chan struct{}
}

// New returns an empty Holder that reads from r.
func New(r datastore.Reader) *Holder { return &Holder{r: r, turn: make(chan struct{}, 1)} }

// wait takes the turn, or returns ctx's error if ctx ends first. The caller
// gives the turn back with done.
func (h *Holder) wait(ctx context.Context) error {
	select {
	case h.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Holder) done() { <-h.turn }

// Load reads the full snapshot and replaces the current one. On error the
// current snapshot stays.
func (h *Holder) Load(ctx context.Context) error {
	if err := h.wait(ctx); err != nil {
		return err
	}
	defer h.done()
	snap, err := h.r.LoadSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("snapshot: load: %w", err)
	}
	h.cur.Store(snap)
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
	if err := h.wait(ctx); err != nil {
		return err
	}
	defer h.done()
	cur := h.Current()
	if cur == nil {
		return ErrNotLoaded
	}
	tenant, err := h.r.LoadTenant(ctx, tenantID)
	if err != nil && !errors.Is(err, datastore.ErrTenantNotProvisioned) {
		return fmt.Errorf("snapshot: reload %s: %w", tenantID, err)
	}
	// Snapshot keys are lowercase, as the store returns them.
	key := strings.ToLower(tenantID)
	if _, had := cur.Tenants[key]; tenant == nil && !had {
		return nil // nothing to drop
	}
	next := *cur
	next.Tenants = maps.Clone(cur.Tenants)
	if tenant == nil {
		delete(next.Tenants, key)
	} else {
		next.Tenants[tenant.ID] = tenant
	}
	h.cur.Store(&next)
	return nil
}

// ReloadKinds reads the shared kinds and the instance revision and swaps
// them in. On error the current snapshot stays.
func (h *Holder) ReloadKinds(ctx context.Context) error {
	if err := h.wait(ctx); err != nil {
		return err
	}
	defer h.done()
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
