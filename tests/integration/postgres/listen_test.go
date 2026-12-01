//go:build integration

package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres"
	"github.com/galaxy-io/latchkey/engine"
)

// firstReconnectPause is the listener's pause before its first reconnect.
// Each one after doubles until a connection lasts.
const firstReconnectPause = 250 * time.Millisecond

// listenTo runs s.Changes and returns what waits for the next notification
// and what stops Changes and waits for it to return.
func listenTo(t *testing.T, s *postgres.Store) (next func() datastore.Notification, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	got := make(chan datastore.Notification, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Changes(ctx, func(n datastore.Notification) { got <- n })
	}()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	next = func() datastore.Notification {
		t.Helper()
		select {
		case n := <-got:
			return n
		case <-time.After(10 * time.Second):
			t.Fatal("no notification within 10s")
			return datastore.Notification{}
		}
	}
	return next, stop
}

// listeners counts the connections listening in db.
func listeners(t *testing.T, db string) int {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), superDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var n int
	err = conn.QueryRow(t.Context(),
		"SELECT count(*) FROM pg_stat_activity WHERE datname = $1 AND query = 'LISTEN latchkey'", db).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Changes starts with a resync, then reports each committed write with its
// tenant, or none for the instance, and its new revision.
func TestChangesReportsWrites(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	s := open(t, appDSN(db))
	next, _ := listenTo(t, s)
	if got := next(); !got.Resync {
		t.Fatalf("first notification = %+v, want a resync", got)
	}

	actor := datastore.Actor{ID: "user:tester"}
	tenant := uuid.NewString()
	_, rev, err := s.EnsureTenant(ctx, tenant, nil, actor)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := next(), (datastore.Notification{Tenant: tenant, Revision: rev}); got != want {
		t.Errorf("after a tenant write got %+v, want %+v", got, want)
	}
	rev, err = s.WriteInstance(ctx, actor, func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(ctx, map[string]engine.Subject{"filament": {Type: engine.Service, ID: "filament"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := next(), (datastore.Notification{Revision: rev}); got != want {
		t.Errorf("after an instance write got %+v, want %+v", got, want)
	}
}

// Any role can notify the channel. Payloads that are not a write's are
// dropped, so the next notification is the real write's.
func TestChangesDropsForeignPayloads(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	s := open(t, appDSN(db))
	next, _ := listenTo(t, s)
	next() // the resync

	app := sqlDB(t, appDSN(db))
	for _, payload := range []string{"", "garbage", "acme", "acme:", "acme:-1", "acme:1.5", ":7", "Not A Tenant:7", "instance:x"} {
		if _, err := app.ExecContext(ctx, "SELECT pg_notify('latchkey', $1)", payload); err != nil {
			t.Fatal(err)
		}
	}
	tenant := uuid.NewString()
	_, rev, err := s.EnsureTenant(ctx, tenant, nil, datastore.Actor{ID: "user:tester"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := next(), (datastore.Notification{Tenant: tenant, Revision: rev}); got != want {
		t.Errorf("got %+v, want only the write's %+v", got, want)
	}
}

// A listener whose connection drops reconnects and resyncs, since it may
// have missed writes, then reports writes again. Connections that drop one
// after another are replaced more and more slowly. It holds one connection
// however often it reconnects, and none once its context ends.
func TestChangesReconnectsOnOneConnection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	s := open(t, appDSN(db))
	next, stop := listenTo(t, s)
	next() // the resync

	started := time.Now()
	for range 3 {
		if err := exec(ctx, superDSN, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '"+db+"' AND query = 'LISTEN latchkey'"); err != nil {
			t.Fatal(err)
		}
		if got := next(); !got.Resync {
			t.Fatalf("after a dropped connection got %+v, want a resync", got)
		}
	}
	if took, want := time.Since(started), 7*firstReconnectPause; took < want {
		t.Fatalf("three reconnects took %s, want the pauses to double to at least %s", took, want)
	}
	if n := listeners(t, db); n != 1 {
		t.Fatalf("%d listening connections after reconnecting, want 1", n)
	}
	tenant := uuid.NewString()
	_, rev, err := s.EnsureTenant(ctx, tenant, nil, datastore.Actor{ID: "user:tester"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := next(), (datastore.Notification{Tenant: tenant, Revision: rev}); got != want {
		t.Errorf("after reconnecting got %+v, want %+v", got, want)
	}

	stop()
	if n := listeners(t, db); n != 0 {
		t.Fatalf("%d listening connections after Changes returned, want 0", n)
	}
}
