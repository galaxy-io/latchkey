package server

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/engine"
)

// notifying is a store that reports changes. The test plays the other
// replica: it writes to the store directly and then sends the change, which
// Changes hands to the server on the listener's own goroutine. It also
// counts what the server reads.
type notifying struct {
	Store
	send      chan datastore.Notification
	handled   chan struct{}
	revisions atomic.Int64
	tenants   atomic.Int64
	kinds     atomic.Int64
	// hang makes every revision read block until its context ends, after
	// signalling hung.
	hang atomic.Bool
	// fail makes every revision read fail.
	fail atomic.Bool
	hung chan struct{}
}

func (n *notifying) Changes(ctx context.Context, each func(datastore.Notification)) {
	for {
		select {
		case <-ctx.Done():
			return
		case c := <-n.send:
			each(c)
			n.handled <- struct{}{}
		}
	}
}

func (n *notifying) Revisions(ctx context.Context, ids []string) (datastore.Revisions, error) {
	n.revisions.Add(1)
	if n.fail.Load() {
		return datastore.Revisions{}, errors.New("database down")
	}
	if n.hang.Load() {
		n.hung <- struct{}{}
		<-ctx.Done()
		return datastore.Revisions{}, ctx.Err()
	}
	return n.Store.Revisions(ctx, ids)
}

func (n *notifying) LoadTenant(ctx context.Context, id string) (*engine.Tenant, error) {
	n.tenants.Add(1)
	return n.Store.LoadTenant(ctx, id)
}

func (n *notifying) LoadKinds(ctx context.Context) (map[string]engine.Kind, uint64, error) {
	n.kinds.Add(1)
	return n.Store.LoadKinds(ctx)
}

// reads is how many times the server has read revisions, a tenant and the
// kinds.
func (n *notifying) reads() [3]int64 {
	return [3]int64{n.revisions.Load(), n.tenants.Load(), n.kinds.Load()}
}

// listening starts a server that holds tenant acme and never polls, so only
// a change can move its snapshot. It returns the server, its store, what
// delivers a change and waits until the server has handled it, and what
// stops Run and waits for it.
func listening(t *testing.T, opts ...Option) (*Server, *notifying, func(datastore.Notification), func()) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureTenant(t.Context(), "acme", nil, tester); err != nil {
		t.Fatal(err)
	}
	n := &notifying{
		Store:   store,
		send:    make(chan datastore.Notification),
		handled: make(chan struct{}, 1),
		hung:    make(chan struct{}, 1),
	}
	s, err := New(t.Context(), n, noCallers{}, Authority{}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	s.pollInterval = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	change := func(c datastore.Notification) {
		t.Helper()
		n.send <- c
		select {
		case <-n.handled:
		case <-time.After(10 * time.Second):
			t.Fatal("the server did not handle the change")
		}
	}
	return s, n, change, stop
}

var tester = datastore.Actor{ID: "test"}

// addGroup changes tenant the way another replica would, past the server,
// and returns the tenant's new revision.
func addGroup(t *testing.T, n *notifying, tenant, group string) uint64 {
	t.Helper()
	rev, err := n.WriteTenant(t.Context(), tenant, tester, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(t.Context(), group)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

// addOwner changes the shared instance the way another replica would and
// returns the new instance revision.
func addOwner(t *testing.T, n *notifying, domain string) uint64 {
	t.Helper()
	rev, err := n.WriteInstance(t.Context(), tester, func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(t.Context(), map[string]engine.Subject{domain: {Type: engine.Service, ID: domain}})
	})
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

// A change to a tenant is served as soon as it is handled, with no poll.
func TestChangeReloadsItsTenant(t *testing.T) {
	s, n, change, _ := listening(t)
	rev := addGroup(t, n, "acme", "ops")
	if got := s.snap.Current().Tenants["acme"].Revision; got >= rev {
		t.Fatalf("the snapshot is at %d before the change arrives, want behind %d", got, rev)
	}
	change(datastore.Notification{Tenant: "acme", Revision: rev})
	if got := s.snap.Current().Tenants["acme"].Revision; got != rev {
		t.Fatalf("the snapshot is at %d after the change, want %d", got, rev)
	}
}

// A tenant provisioned through another replica is loaded on its change.
func TestChangeLoadsANewTenant(t *testing.T) {
	s, n, change, _ := listening(t)
	_, rev, err := n.EnsureTenant(t.Context(), "globex", nil, tester)
	if err != nil {
		t.Fatal(err)
	}
	change(datastore.Notification{Tenant: "globex", Revision: rev})
	if _, held := s.snap.Current().Tenants["globex"]; !held {
		t.Fatal("the snapshot does not hold a tenant whose provisioning it was told of")
	}
}

// A change to the shared domains and kinds moves the instance revision.
func TestChangeReloadsTheInstance(t *testing.T) {
	s, n, change, _ := listening(t)
	rev := addOwner(t, n, "filament")
	change(datastore.Notification{Revision: rev})
	if got := s.snap.Current().InstanceRevision; got != rev {
		t.Fatalf("the snapshot's instance revision is %d after the change, want %d", got, rev)
	}
}

// A change the snapshot already has, as after this replica's own write,
// reads nothing.
func TestChangeAlreadyHeldReadsNothing(t *testing.T) {
	s, n, change, _ := listening(t)
	cur := s.snap.Current()
	before := n.reads()
	change(datastore.Notification{Tenant: "acme", Revision: cur.Tenants["acme"].Revision})
	change(datastore.Notification{Revision: cur.InstanceRevision})
	if after := n.reads(); after != before {
		t.Fatalf("reads went from %v to %v for changes already held", before, after)
	}
}

// docs/pages/guides/concepts/security.mdx: "Replicas treat a notification
// as a prompt to read the access revision ... A forged notification costs
// at most one revision read." Forged changes, for a held tenant, an unknown
// one and the instance, each read the revisions once, load nothing and
// leave the snapshot as it was.
func TestForgedChangeCostsOneRevisionRead(t *testing.T) {
	s, n, change, _ := listening(t)
	for _, forged := range []datastore.Notification{
		{Tenant: "acme", Revision: 1 << 40},
		{Tenant: "nobody", Revision: 1 << 40},
		{Revision: 1 << 40},
	} {
		snap, before := s.snap.Current(), n.reads()
		change(forged)
		after := n.reads()
		if want := [3]int64{before[0] + 1, before[1], before[2]}; after != want {
			t.Errorf("%+v: reads went from %v to %v, want one revision read and no load", forged, before, after)
		}
		if s.snap.Current() != snap {
			t.Errorf("%+v: the snapshot was replaced", forged)
		}
	}
}

// After a reconnect anything may have been missed, so a resync brings every
// tenant and the instance up to the database.
func TestResyncCatchesUpEverything(t *testing.T) {
	s, n, change, _ := listening(t)
	rev := addGroup(t, n, "acme", "ops")
	instanceRev := addOwner(t, n, "filament")
	change(datastore.Notification{Resync: true})
	cur := s.snap.Current()
	if cur.Tenants["acme"].Revision != rev || cur.InstanceRevision != instanceRev {
		t.Fatalf("after a resync the snapshot is at tenant %d and instance %d, want %d and %d",
			cur.Tenants["acme"].Revision, cur.InstanceRevision, rev, instanceRev)
	}
}

// A change whose read fails is tried once and left to the next poll, so a
// run of them cannot hold the listener.
func TestFailedChangeIsNotRetried(t *testing.T) {
	_, n, change, _ := listening(t)
	n.fail.Store(true)
	before := n.reads()
	change(datastore.Notification{Tenant: "acme", Revision: 1 << 40})
	change(datastore.Notification{Revision: 1 << 40})
	if after, want := n.reads(), [3]int64{before[0] + 2, before[1], before[2]}; after != want {
		t.Fatalf("reads went from %v to %v, want one failed revision read per change", before, after)
	}
}

// The listener is one goroutine that ends with Run, even while it is
// handling a change whose read hangs.
func TestListenerEndsWithRun(t *testing.T) {
	_, n, _, stop := listening(t)
	n.hang.Store(true)
	n.send <- datastore.Notification{Tenant: "acme", Revision: 1 << 40}
	<-n.hung
	stopped := make(chan struct{})
	go func() { defer close(stopped); stop() }()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return while a change was being handled")
	}
}
