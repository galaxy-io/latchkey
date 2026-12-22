package main

import (
	"path/filepath"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/engine"
)

// bootstrap gives the tenant everything the configuration names.
func TestBootstrap(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	derek := engine.Subject{Type: engine.User, ID: "derek"}
	if err := bootstrap(t.Context(), store, &Bootstrap{
		Tenant: "acme", Admin: &derek, Groups: []datastore.StartingGroup{{ExternalID: "members", Role: "creator"}},
	}); err != nil {
		t.Fatal(err)
	}
	roles := map[string]engine.MemberType{}
	if _, err := store.ReadTenant(t.Context(), "acme", func(tx datastore.TenantReadTx) error {
		bindings, _, err := tx.ListBindings(t.Context(), datastore.BindingFilter{TenantScope: true}, datastore.Page{Limit: 10})
		for _, b := range bindings {
			roles[b.Role] = b.MemberType
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if roles["admin"] != engine.MemberUser || roles["creator"] != engine.MemberGroup {
		t.Errorf("bindings by role = %v, want admin for derek and creator for the group", roles)
	}
}
