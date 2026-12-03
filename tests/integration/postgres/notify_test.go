//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// A committed change sends NOTIFY latchkey with '<tenant>:<revision>' or
// 'instance:<revision>', the payloads replicas reload on. A no-op sends
// nothing.
func TestWriteNotifies(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	s := open(t, appDSN(db))

	listener, err := pgx.Connect(ctx, appDSN(db))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close(context.Background()) })
	if _, err := listener.Exec(ctx, "LISTEN latchkey"); err != nil {
		t.Fatal(err)
	}
	next := func(want string) {
		t.Helper()
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		n, err := listener.WaitForNotification(waitCtx)
		if err != nil {
			t.Fatal(err)
		}
		if n.Payload != want {
			t.Errorf("NOTIFY payload = %q, want %q", n.Payload, want)
		}
	}

	actor := datastore.Actor{ID: "user:tester"}
	tenant := uuid.NewString()
	_, rev, err := s.EnsureTenant(ctx, tenant, nil, actor)
	if err != nil {
		t.Fatal(err)
	}
	next(fmt.Sprintf("%s:%d", tenant, rev))

	// Notifications arrive in commit order, so if a no-op sent one it would
	// come before the next change's.
	setOwner := func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(ctx, map[string]engine.Subject{"filament": {Type: engine.Service, ID: "filament"}})
	}
	noop := func(datastore.TenantTx) error { return nil }
	if _, _, err := s.EnsureTenant(ctx, tenant, nil, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteTenant(ctx, tenant, actor, noop); err != nil {
		t.Fatal(err)
	}
	rev, err = s.WriteTenant(ctx, tenant, actor, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(ctx, "data-eng")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	next(fmt.Sprintf("%s:%d", tenant, rev))

	if rev, err = s.WriteInstance(ctx, actor, setOwner); err != nil {
		t.Fatal(err)
	}
	next(fmt.Sprintf("instance:%d", rev))
	if _, err := s.WriteInstance(ctx, actor, setOwner); err != nil {
		t.Fatal(err)
	}
	rev, err = s.WriteTenant(ctx, tenant, actor, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(ctx, "ops")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	next(fmt.Sprintf("%s:%d", tenant, rev))

	// Directory sync notifies the same way, and its no-op sends nothing.
	if _, err := s.WriteDirectory(ctx, tenant, actor, func(datastore.DirectoryTx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	rev, err = s.WriteDirectory(ctx, tenant, actor, func(tx datastore.DirectoryTx) error {
		_, err := tx.UpsertGroup(ctx, "x1", "Eng", 1)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	next(fmt.Sprintf("%s:%d", tenant, rev))
}
