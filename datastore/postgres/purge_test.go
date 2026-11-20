//go:build integration

package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/engine"
)

// A product role purges a deleted resource's bindings with purge_resource,
// inside its own transaction. Its audit entry has the shape PurgeResource
// writes, so readers of the log handle one shape.
func TestPurgeResourceFunction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	s := open(t, appDSN(db))
	actor := datastore.Actor{ID: "user:tester"}

	tenant := "org_01HPURGE000000000000000000" // tenant ids are opaque text
	if _, _, err := s.EnsureTenant(ctx, tenant, nil, actor); err != nil {
		t.Fatal(err)
	}
	pipeline := engine.Kind{Name: "filament.pipeline", Actions: []engine.Action{engine.Read, engine.Update}, ResourceScoped: true}
	if _, err := s.WriteInstance(ctx, actor, func(tx datastore.InstanceTx) error {
		if err := tx.SetDomainOwners(ctx, map[string]engine.Subject{"filament": {Type: engine.Service, ID: "filament"}}); err != nil {
			return err
		}
		_, _, err := tx.RegisterDomain(ctx, datastore.DomainSpec{Name: "filament", Version: "v1.0.0", Kinds: []engine.Kind{pipeline}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A binding on each of two pipelines: the function purges p1, and
	// PurgeResource p2.
	if _, err := s.WriteTenant(ctx, tenant, actor, func(tx datastore.TenantTx) error {
		if _, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: engine.Subject{Type: engine.User, ID: "derek"}}); err != nil {
			return err
		}
		for _, resource := range []string{"p1", "p2"} {
			if _, err := tx.CreateBinding(ctx, datastore.BindingSpec{
				Role: "creator", MemberType: engine.MemberUser, MemberID: "derek", Kind: pipeline.Name, ResourceID: resource,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Roles are per cluster; the database name makes this one unique.
	product := db + "_product"
	if err := exec(ctx, superDSN, "CREATE ROLE "+product+" LOGIN PASSWORD 'product' IN ROLE latchkey_purger"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := exec(context.Background(), superDSN, "DROP ROLE "+product); err != nil {
			t.Error(err)
		}
	})
	if err := exec(ctx, ownerDSN(db), "UPDATE domains SET db_role = '"+product+"' WHERE name = 'filament'"); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, connString(db, product, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	revs, err := s.Revisions(ctx, []string{tenant})
	if err != nil {
		t.Fatal(err)
	}
	purge := "SELECT latchkey.purge_resource($1, $2, $3)"
	var rev *int64
	if err := conn.QueryRow(ctx, purge, tenant, pipeline.Name, "p1").Scan(&rev); err != nil {
		t.Fatal(err)
	}
	if rev == nil || policy.Revision(*rev) != revs.Tenants[tenant]+1 {
		t.Errorf("purge_resource = %v, want revision %d", rev, revs.Tenants[tenant]+1)
	}
	if err := conn.QueryRow(ctx, purge, tenant, pipeline.Name, "p1").Scan(&rev); err != nil || rev != nil {
		t.Errorf("purging again = %v, %v; want NULL", rev, err)
	}
	if _, err := s.WriteTenant(ctx, tenant, actor, func(tx datastore.TenantTx) error {
		n, err := tx.PurgeResource(ctx, engine.Subject{Type: engine.Service, ID: "filament"}, pipeline.Name, "p2")
		if err == nil && n != 1 {
			t.Errorf("PurgeResource purged %d bindings, want 1", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	type purged struct {
		Kind       string `json:"kind"`
		ResourceID string `json:"resource_id"`
	}
	rows, err := s.pool.Query(ctx, "SELECT after FROM audit_log WHERE tenant_id = $1 AND operation = 'resource.purge' ORDER BY id", tenant)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (purged, error) {
		var (
			after []byte
			p     purged
		)
		if err := row.Scan(&after); err != nil {
			return p, err
		}
		dec := json.NewDecoder(bytes.NewReader(after))
		dec.DisallowUnknownFields()
		err := dec.Decode(&p)
		return p, err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []purged{{pipeline.Name, "p1"}, {pipeline.Name, "p2"}}
	if !slices.Equal(got, want) {
		t.Errorf("purge audit entries = %+v, want %+v", got, want)
	}
}
