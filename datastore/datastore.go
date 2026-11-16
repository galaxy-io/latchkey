// Package datastore defines what the server needs from a Latchkey datastore.
// Postgres (datastore/postgres) and SQLite (datastore/sqlite) implement it,
// and datastore/storetest is the suite both must pass. Policy comes back as
// the engine's types, so there is one model of it.
package datastore

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/galaxy-io/latchkey/engine"
)

var (
	// ErrSchemaBehind means the database is missing migrations this build
	// needs. Run `server -migrate` first, or Migrate from an embedding product.
	ErrSchemaBehind = errors.New("datastore: schema is behind this build; run server -migrate")
	// ErrTenantNotProvisioned means the tenant has no revision row, or its id
	// is not a UUID.
	ErrTenantNotProvisioned = errors.New("datastore: tenant not provisioned")
)

// Store is everything the server needs from a datastore. Consumers take the
// smallest piece they use: the snapshot loader takes a Reader.
type Store interface {
	Lifecycle
	Reader
	Writer
}

// Lifecycle opens, upgrades and checks the database.
type Lifecycle interface {
	// Migrate applies pending migrations. Running it again is safe. On
	// Postgres it needs owner credentials, and an advisory lock makes
	// concurrent runs from any number of processes safe. SQLite has one
	// owning process: concurrent runs in it are safe, but another process
	// must not migrate the same file at once.
	Migrate(ctx context.Context) error
	// CheckSchema returns ErrSchemaBehind when the database lacks a
	// migration this build ships. It never migrates. A newer schema passes,
	// because every migration stays compatible with the previous release.
	CheckSchema(ctx context.Context) error
	// Close releases the connections. The store is unusable afterward.
	Close() error
}

// Reader reads policy for the snapshot.
//
// Every method reads in one consistent transaction, so the revisions it
// returns match the rows it returns. Tenant ids are UUIDs in any form
// TenantID accepts, and results use its canonical form. What a method returns
// belongs to the caller; the store keeps no reference to it.
//
// The rules every backend applies:
//   - A tenant is provisioned when it has a revision row. Rows of any other
//     tenant are left out.
//   - A soft-deleted group is left out with its memberships, so it grants
//     nothing. Its bindings stay, and load, so a recreated group gets them
//     back.
//   - Only custom roles load. The engine computes the built-in roles.
//   - Bindings come in creation order, then by id, so the engine reports
//     the same granting binding on every replica.
//   - Memberships and permissions come in a fixed order, so two reads of the
//     same data are equal.
type Reader interface {
	// LoadSnapshot reads the kinds and every provisioned tenant.
	LoadSnapshot(ctx context.Context) (*engine.Snapshot, error)
	// LoadTenant reads one tenant, exactly as LoadSnapshot would. It returns
	// ErrTenantNotProvisioned when the tenant is not provisioned.
	LoadTenant(ctx context.Context, tenantID string) (*engine.Tenant, error)
	// LoadKinds reads the shared kinds and the instance revision.
	LoadKinds(ctx context.Context) (kinds map[string]engine.Kind, instanceRevision uint64, err error)
	// Revisions reads the current revisions of the given tenants and of the
	// instance, for read-your-writes and the polling backstop. A tenant that
	// is not provisioned, or whose id is not a UUID, is left out of the map.
	Revisions(ctx context.Context, tenantIDs []string) (Revisions, error)
}

// Revisions are the current revision counters, keyed by canonical tenant id.
type Revisions struct {
	Tenants  map[string]uint64
	Instance uint64
}

// TenantID parses id as a UUID and returns its canonical lowercase form.
// It reports false when id is not a UUID. Normalize tenant ids with it
// wherever they enter, so every map and query uses the same key.
func TenantID(id string) (string, bool) {
	u, err := uuid.Parse(id)
	if err != nil {
		return "", false
	}
	return u.String(), true
}
