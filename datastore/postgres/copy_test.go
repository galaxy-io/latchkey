//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/export"
	"github.com/galaxy-io/latchkey/datastore/postgres"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/datastore/storetest"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/snapshot"
)

// source is a migrated latchkey.db for t, closed again so Copy reads it
// as the stopped product left it.
func source(t *testing.T, seed func(*sqlite.Store)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "latchkey.db")
	s, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	seed(s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// reopen opens the exported file again, for comparing against.
func reopen(t *testing.T, path string) *sqlite.Store {
	t.Helper()
	s, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// sameSnapshot fails t unless the target, freshly exported into, loads the
// file's policy, one instance revision on for the export's own write. Equal
// kinds and tenants give every check the same answer.
func sameSnapshot(t *testing.T, want, got datastore.Reader) {
	t.Helper()
	a, err := want.LoadSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := got.LoadSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if b.InstanceRevision != a.InstanceRevision+1 {
		t.Errorf("instance revision = %d, want the file's %d plus the export", b.InstanceRevision, a.InstanceRevision)
	}
	b.InstanceRevision = a.InstanceRevision
	if !reflect.DeepEqual(a, b) {
		t.Errorf("snapshots differ:\nsqlite   %+v\npostgres %+v", a, b)
	}
}

// The worked example, exported, gives every answer it gave on SQLite.
func TestCopyWorkedExample(t *testing.T) {
	t.Parallel()
	fixture, err := os.ReadFile("../sqlite/testdata/worked_example.sql")
	if err != nil {
		t.Fatal(err)
	}
	path := source(t, func(*sqlite.Store) {})
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), string(fixture)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	dsn, target := postgres.NewTarget(t, true)
	got, err := export.Copy(t.Context(), path, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{storetest.Acme, storetest.Globex}; !slices.Equal(got.Tenants, want) {
		t.Errorf("tenants = %v, want %v", got.Tenants, want)
	}
	sameSnapshot(t, reopen(t, path), target)
}

// A policy built through the write path keeps its answers, revisions and
// audit history.
func TestCopyKeepsHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	actor := datastore.Actor{ID: "user:derek"}
	pipeline := engine.Kind{Name: "filament.pipeline", Actions: []engine.Action{engine.Read, engine.Update}, ResourceScoped: true}
	path := source(t, func(s *sqlite.Store) {
		if _, err := s.WriteInstance(ctx, datastore.Actor{ID: "config"}, func(tx datastore.InstanceTx) error {
			if err := tx.SetDomainOwners(ctx, map[string]engine.Subject{"filament": {Type: engine.Service, ID: "filament"}}); err != nil {
				return err
			}
			_, _, err := tx.RegisterDomain(ctx, datastore.DomainSpec{Name: "filament", Version: "v1.0.0", DisplayName: "Filament", Kinds: []engine.Kind{pipeline}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for _, tenant := range []string{"acme", "initech"} {
			if _, _, err := s.EnsureTenant(ctx, tenant, &engine.Subject{Type: engine.User, ID: "derek"}, actor); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.WriteTenant(ctx, "acme", actor, func(tx datastore.TenantTx) error {
			for _, who := range []engine.Subject{{Type: engine.User, ID: "bob"}, {Type: engine.User, ID: "eve"}, {Type: engine.Service, ID: "robot"}} {
				if _, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: who, DisplayName: "Who " + who.ID}); err != nil {
					return err
				}
			}
			if _, err := tx.SetSubjectActive(ctx, engine.Subject{Type: engine.User, ID: "eve"}, false); err != nil {
				return err
			}
			if _, err := tx.CreateRole(ctx, datastore.RoleSpec{Name: "editor", Description: "Edits pipelines", Permissions: []engine.Permission{{KindPattern: "filament.*", Action: engine.Update}}}); err != nil {
				return err
			}
			g, err := tx.CreateGroup(ctx, "data-eng")
			if err != nil {
				return err
			}
			if err := tx.AddMembers(ctx, g.ID, []engine.Subject{{Type: engine.User, ID: "bob"}}); err != nil {
				return err
			}
			if _, err := tx.CreateBinding(ctx, datastore.BindingSpec{Role: "editor", MemberType: engine.MemberGroup, MemberID: g.ID}); err != nil {
				return err
			}
			if _, err := tx.CreateBinding(ctx, datastore.BindingSpec{Role: "creator", MemberType: engine.MemberService, MemberID: "robot", Kind: pipeline.Name, ResourceID: "p1"}); err != nil {
				return err
			}
			gone, err := tx.CreateBinding(ctx, datastore.BindingSpec{Role: "creator", MemberType: engine.MemberUser, MemberID: "bob", Kind: pipeline.Name, ResourceID: "p2"})
			if err != nil {
				return err
			}
			return tx.DeleteBinding(ctx, gone.ID)
		}); err != nil {
			t.Fatal(err)
		}
	})

	dsn, target := postgres.NewTarget(t, true)
	got, err := export.Copy(ctx, path, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Tenants, []string{"acme", "initech"}) {
		t.Errorf("tenants = %v", got.Tenants)
	}
	src := reopen(t, path)
	sameSnapshot(t, src, target)

	audit := func(s interface {
		datastore.TenantReader
		datastore.InstanceAuditReader
	}, tenant string,
	) []datastore.AuditEntry {
		t.Helper()
		var entries []datastore.AuditEntry
		var err error
		if tenant == "" {
			entries, _, err = s.ListInstanceAudit(ctx, datastore.AuditFilter{}, datastore.Page{Limit: 1000})
		} else {
			_, err = s.ReadTenant(ctx, tenant, func(tx datastore.TenantReadTx) error {
				var err error
				entries, _, err = tx.ListAudit(ctx, datastore.AuditFilter{}, datastore.Page{Limit: 1000})
				return err
			})
		}
		if err != nil {
			t.Fatal(err)
		}
		entries = slices.DeleteFunc(entries, func(e datastore.AuditEntry) bool { return e.Operation == "policy.import" })
		for i := range entries {
			entries[i].ID = "" // ids are the target's own
			// jsonb keeps the value, not the text, so compare values.
			entries[i].Before, entries[i].After = canonical(t, entries[i].Before), canonical(t, entries[i].After)
			entries[i].CreatedAt = entries[i].CreatedAt.UTC()
		}
		return entries
	}
	for _, tenant := range []string{"", "acme", "initech"} {
		want, got := audit(src, tenant), audit(target, tenant)
		if len(want) == 0 || !reflect.DeepEqual(want, got) {
			t.Errorf("audit of %q differs:\nsqlite   %+v\npostgres %+v", tenant, want, got)
		}
	}
	// The export's own entry has a revision no copied entry has.
	newest, _, err := target.ListInstanceAudit(ctx, datastore.AuditFilter{}, datastore.Page{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if last := audit(src, "")[0].Revision; newest[0].Operation != "policy.import" || newest[0].Revision != last+1 {
		t.Errorf("export entry = %s at %d, want policy.import at %d", newest[0].Operation, newest[0].Revision, last+1)
	}
}

// Copy refuses, and writes nothing, when the versions differ, the target
// holds data or the file is missing.
func TestCopyRefuses(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	migrated := source(t, func(*sqlite.Store) {})
	unmigrated := filepath.Join(t.TempDir(), "old.db")
	if db, err := sql.Open("sqlite", "file:"+unmigrated); err != nil {
		t.Fatal(err)
	} else if _, err := db.ExecContext(ctx, "CREATE TABLE t (x)"); err != nil {
		t.Fatal(err)
	} else {
		_ = db.Close()
	}
	missing := filepath.Join(t.TempDir(), "missing.db")
	behind := source(t, func(*sqlite.Store) {})
	if db, err := sql.Open("sqlite", "file:"+behind); err != nil {
		t.Fatal(err)
	} else if _, err := db.ExecContext(ctx, "DELETE FROM goose_db_version WHERE version_id > 0"); err != nil {
		t.Fatal(err)
	} else {
		_ = db.Close()
	}

	withTenant := func(t *testing.T, s *postgres.Store) {
		if _, _, err := s.EnsureTenant(ctx, "acme", nil, datastore.Actor{ID: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	withKinds := func(t *testing.T, s *postgres.Store) {
		if _, err := s.WriteInstance(ctx, datastore.Actor{ID: "test"}, func(tx datastore.InstanceTx) error {
			if err := tx.SetDomainOwners(ctx, map[string]engine.Subject{"alchemy": {Type: engine.Service, ID: "alchemy"}}); err != nil {
				return err
			}
			_, _, err := tx.RegisterDomain(ctx, datastore.DomainSpec{Name: "alchemy", Version: "v1.0.0", Kinds: []engine.Kind{{Name: "alchemy.function", Actions: []engine.Action{engine.Read}}}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		path     string
		migrated bool
		seed     func(*testing.T, *postgres.Store)
		want     error
	}{
		"an unmigrated file":         {unmigrated, true, nil, export.ErrSchemaVersion},
		"a file behind this build":   {behind, true, nil, export.ErrSchemaVersion},
		"an unmigrated target":       {migrated, false, nil, export.ErrSchemaVersion},
		"a target with a tenant":     {migrated, true, withTenant, export.ErrNotEmpty},
		"a target with kinds":        {migrated, true, withKinds, export.ErrNotEmpty},
		"a file that does not exist": {missing, true, nil, os.ErrNotExist},
	} {
		t.Run(name, func(t *testing.T) {
			dsn, target := postgres.NewTarget(t, tc.migrated)
			if tc.seed != nil {
				tc.seed(t, target)
			}
			var before datastore.Revisions
			if tc.migrated {
				var err error
				if before, err = target.Revisions(ctx, []string{"acme"}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := export.Copy(ctx, tc.path, dsn); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.migrated {
				after, err := target.Revisions(ctx, []string{"acme"})
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before, after) {
					t.Errorf("a refused copy changed the target: %+v -> %+v", before, after)
				}
			}
		})
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Copy created the missing file: %v", err)
	}
}

// A service that started once has written its configured owners. Copy fills
// those domains in and keeps the configured owner, and every tenant and the
// instance are announced on commit.
func TestCopyIntoAStartedService(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pipeline := engine.Kind{Name: "filament.pipeline", Actions: []engine.Action{engine.Read}, ResourceScoped: true}
	path := source(t, func(s *sqlite.Store) {
		if _, err := s.WriteInstance(ctx, datastore.Actor{ID: "config"}, func(tx datastore.InstanceTx) error {
			if err := tx.SetDomainOwners(ctx, map[string]engine.Subject{"filament": {Type: engine.Service, ID: "filament"}}); err != nil {
				return err
			}
			_, _, err := tx.RegisterDomain(ctx, datastore.DomainSpec{Name: "filament", Version: "v1.0.0", Kinds: []engine.Kind{pipeline}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.EnsureTenant(ctx, "acme", nil, datastore.Actor{ID: "test"}); err != nil {
			t.Fatal(err)
		}
	})
	dsn, target := postgres.NewTarget(t, true)
	// Two owner changes put the target's instance revision past the file's.
	configured := engine.Subject{Type: engine.Service, ID: "filament-prod"}
	for _, owner := range []engine.Subject{{Type: engine.Service, ID: "filament-old"}, configured} {
		if _, err := target.WriteInstance(ctx, datastore.Actor{ID: "config"}, func(tx datastore.InstanceTx) error {
			return tx.SetDomainOwners(ctx, map[string]engine.Subject{"filament": owner})
		}); err != nil {
			t.Fatal(err)
		}
	}

	// A replica already serving the target.
	replica := snapshot.New(target)
	if err := replica.Load(ctx); err != nil {
		t.Fatal(err)
	}

	listen, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listen.Close(context.Background()) })
	if _, err := listen.Exec(ctx, "LISTEN latchkey"); err != nil {
		t.Fatal(err)
	}

	if _, err := export.Copy(ctx, path, dsn); err != nil {
		t.Fatal(err)
	}
	snap, err := target.LoadSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Kinds[pipeline.Name]; !ok || snap.Tenants["acme"] == nil {
		t.Errorf("kinds %v, tenants %v; want filament.pipeline and acme", snap.Kinds, snap.Tenants)
	}
	if snap.InstanceRevision != 3 {
		t.Errorf("instance revision = %d, want 3, past the target's 2 and the file's 1", snap.InstanceRevision)
	}
	// The export audits itself at the new instance revision.
	entries, _, err := target.ListInstanceAudit(ctx, datastore.AuditFilter{}, datastore.Page{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if e := entries[0]; e.Operation != "policy.import" || e.Actor != "export" || e.Revision != 3 || string(canonical(t, e.After)) != `{"tenants":["acme"]}` {
		t.Errorf("newest instance entry = %s by %s at %d: %s", e.Operation, e.Actor, e.Revision, e.After)
	}
	// The running replica's next poll loads the copied kinds.
	if err := replica.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := replica.Current().Kinds[pipeline.Name]; !ok {
		t.Error("a running replica did not pick up the copied kinds")
	}
	var owner string
	if err := listen.QueryRow(ctx, "SELECT owner_type || ':' || owner_id FROM domains WHERE name = 'filament'").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != configured.String() {
		t.Errorf("owner = %s, want the configured %s", owner, configured)
	}

	heard := map[string]bool{}
	for len(heard) < 2 {
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		n, err := listen.WaitForNotification(waitCtx)
		cancel()
		if err != nil {
			t.Fatalf("heard %v, then: %v", heard, err)
		}
		channel, _, _ := strings.Cut(n.Payload, ":")
		heard[channel] = true
	}
	if !heard["acme"] || !heard["instance"] {
		t.Errorf("notified %v, want acme and instance", heard)
	}
}

// canonical re-encodes JSON with sorted keys and no spaces.
func canonical(t *testing.T, raw []byte) []byte {
	t.Helper()
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A product that stopped without closing leaves its last writes in the
// -wal file. Copy reads them.
func TestCopyAfterAnUncleanStop(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	live := filepath.Join(t.TempDir(), "latchkey.db")
	s, err := sqlite.Open(live)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.EnsureTenant(ctx, "acme", &engine.Subject{Type: engine.User, ID: "derek"}, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	// The files as a crash would leave them, with the store still open.
	crashed := filepath.Join(t.TempDir(), "latchkey.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(live + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(crashed+suffix, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := os.Stat(crashed + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("no -wal to read: %v", err)
	}

	dsn, target := postgres.NewTarget(t, true)
	got, err := export.Copy(ctx, crashed, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Tenants, []string{"acme"}) {
		t.Errorf("tenants = %v, want acme from the -wal", got.Tenants)
	}
	want, err := s.LoadTenant(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	copied, err := target.LoadTenant(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, copied) {
		t.Errorf("acme differs:\nsqlite   %+v\npostgres %+v", want, copied)
	}
}

// A tenant provisioned while Copy starts waits for it. Copy sees the tenant
// once it commits and refuses, rather than copying next to it.
func TestCopyWaitsForATenantBeingProvisioned(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := source(t, func(s *sqlite.Store) {
		if _, _, err := s.EnsureTenant(ctx, "acme", nil, datastore.Actor{ID: "test"}); err != nil {
			t.Fatal(err)
		}
	})
	dsn, _ := postgres.NewTarget(t, true)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	provisioning, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provisioning.Exec(ctx, "INSERT INTO access_revision (tenant_id) VALUES ('initech')"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := export.Copy(ctx, path, dsn)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("Copy finished while a tenant was being provisioned: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := provisioning.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, export.ErrNotEmpty) {
		t.Errorf("err = %v, want ErrNotEmpty", err)
	}
}
