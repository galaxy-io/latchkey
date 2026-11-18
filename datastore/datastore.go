// Package datastore defines what the server needs from a Latchkey datastore.
// Postgres (datastore/postgres) and SQLite (datastore/sqlite) implement it,
// and datastore/storetest is the suite both must pass. Policy comes back as
// the engine's types, so there is one model of it.
package datastore

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/galaxy-io/latchkey/engine"
)

var (
	// ErrSchemaBehind means the database is missing migrations this build
	// needs. Run `server -migrate` first, or Migrate from an embedding product.
	ErrSchemaBehind = errors.New("datastore: schema is behind this build; run server -migrate")
	// ErrTenantNotProvisioned means the tenant has no revision row. An id
	// ValidTenantID refuses can never have one.
	ErrTenantNotProvisioned = errors.New("datastore: tenant not provisioned")
)

// Store is everything the server needs from a datastore. Consumers take the
// smallest piece they use: the snapshot loader takes a Reader.
type Store interface {
	Lifecycle
	Reader
	Writer
	DirectoryWriter
	AuditReader
	DomainReader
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
// returns match the rows it returns. Tenant ids are opaque and compared
// exactly; see ValidTenantID. What a method returns belongs to the caller;
// the store keeps no reference to it.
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
	// is not provisioned is left out of the map.
	Revisions(ctx context.Context, tenantIDs []string) (Revisions, error)
}

// DomainReader reads the registered domains. Domains decide nothing, so the
// snapshot never holds them.
type DomainReader interface {
	// ListDomains returns every registered domain in name order.
	ListDomains(ctx context.Context) ([]Domain, error)
}

// Domain is a registered product: the prefix of its kind names, and what
// people see for it.
type Domain struct {
	Name        string
	DisplayName string // empty shows the name as it is
	LogoURL     string // empty shows no logo
}

// AuditReader reads the audit log. The log lives only in the database, so
// the snapshot never holds it.
type AuditReader interface {
	// ListAudit returns one page of the entries q selects, newest first, and
	// how many it selects in all. Both come from one consistent read.
	ListAudit(ctx context.Context, q AuditQuery) (entries []AuditEntry, total int, err error)
}

// AuditQuery selects audit entries.
type AuditQuery struct {
	// Tenant selects one tenant's entries. Empty selects the instance-level
	// entries, for domains and kinds.
	Tenant string
	// Since, when set, leaves out entries written before it.
	Since time.Time
	// Actor, when set, keeps only the entries it wrote.
	Actor string
	// Entity, when set, keeps only the entries whose operation starts with
	// it and a dot, such as "binding" for "binding.create".
	Entity string
	// Offset entries are skipped, and at most Limit returned.
	Offset, Limit int
}

// AuditEntry is one write as the audit log records it.
type AuditEntry struct {
	ID string
	// Tenant is empty for an instance-level write.
	Tenant string
	// Revision is the tenant revision the write produced, or the instance
	// revision.
	Revision     uint64
	Actor        string
	Impersonator string
	Operation    string
	// Before and After are JSON objects, nil where the change has none.
	Before, After []byte
	CreatedAt     time.Time
}

// Revisions are the current revision counters, keyed by tenant id.
type Revisions struct {
	Tenants  map[string]uint64
	Instance uint64
}

var tenantIDRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ValidTenantID reports whether id can name a tenant. A tenant id is an
// opaque string the deployment chooses: the platform's tenant id, an identity
// provider's organization id, or a product's own. It is 1 to 64 characters
// from A-Z, a-z, 0-9, '.', '_' and '-', and not "instance", which names the
// instance in change notifications. Ids are compared exactly, with no case
// folding or trimming.
func ValidTenantID(id string) bool {
	return tenantIDRE.MatchString(id) && id != "instance"
}
