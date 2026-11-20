package datastore

import (
	"context"
	"time"

	"github.com/galaxy-io/latchkey/engine"
)

// TenantReader reads one tenant's records for the management API straight
// from the database, not from the snapshot, so a list always holds the
// caller's own last write, whichever replica serves it.
type TenantReader interface {
	// ReadTenant runs fn in one read-only transaction and returns the
	// tenant's revision as fn saw it, so every read in fn agrees with it.
	// It returns ErrTenantNotProvisioned for a tenant EnsureTenant has not
	// provisioned, and fn's error unchanged. fn must not call the store.
	ReadTenant(ctx context.Context, tenantID string, fn func(TenantReadTx) error) (revision uint64, err error)
}

// TenantReadTx reads one tenant in one transaction. Every list returns one
// page of rows in a fixed order and the total across all pages, so a page
// boundary never repeats or skips a row while the tenant is unchanged.
type TenantReadTx interface {
	// IsAdmin reports whether s is a known, active subject of the tenant
	// that holds Admin at tenant scope, directly, through a group it is in,
	// or, for a user, through the built-in group. It answers exactly as
	// engine.Snapshot.IsAdmin does for the same rows: a deleted directory
	// group grants nothing, and a subject never stored is never an Admin.
	IsAdmin(ctx context.Context, s engine.Subject) (bool, error)

	// ListRoles lists the built-in roles, admin, creator and viewer, then
	// the tenant's custom roles by name. Built-in roles carry no
	// permissions, since theirs are computed from the kinds.
	ListRoles(ctx context.Context, p Page) ([]Role, int, error)
	// GetRole returns a built-in or custom role by name, or ErrNotFound.
	GetRole(ctx context.Context, name string) (Role, error)

	// ListBindings lists the bindings f matches, oldest first, each with its
	// role's name.
	ListBindings(ctx context.Context, f BindingFilter, p Page) ([]Binding, int, error)

	// ListGroups lists the built-in group, then the other groups by name.
	// A non-empty search keeps the groups whose name contains it, ignoring
	// the case of ASCII letters only, so "émile" does not find "Émile". That
	// is the one folding SQLite and Postgres share. Deleted directory groups
	// are left out.
	ListGroups(ctx context.Context, search string, p Page) ([]Group, int, error)
	// ListMembers lists a group's members by type and id. The built-in
	// group's members are every active user, and its stored rows are none.
	// It returns ErrNotFound for a group the tenant lacks or has deleted.
	ListMembers(ctx context.Context, groupID string, p Page) ([]engine.Subject, int, error)

	// ListSubjects lists the tenant's subjects by type and id. A non-empty
	// search keeps the subjects whose id, display name or email contains it,
	// ignoring the case of ASCII letters only, as ListGroups does.
	ListSubjects(ctx context.Context, search string, p Page) ([]Subject, int, error)
	// GetSubject returns one subject, or ErrNotFound.
	GetSubject(ctx context.Context, s engine.Subject) (Subject, error)

	// ListAudit lists the tenant's audit entries f matches, newest first.
	// Entries one transaction wrote share a time, so their order breaks by
	// id, the newest written first. The total counts every match in the
	// retained log, so each call costs a scan of the tenant's entries since
	// f.Since, and more with an entity, which no index covers.
	ListAudit(ctx context.Context, f AuditFilter, p Page) ([]AuditEntry, int, error)
}

// InstanceAuditReader reads the instance-level audit entries, the writes to
// domains and kinds, which belong to no tenant.
type InstanceAuditReader interface {
	// ListInstanceAudit lists the instance-level entries f matches, in one
	// read-only transaction, in ListAudit's order. It never lists a
	// tenant's entries.
	ListInstanceAudit(ctx context.Context, f AuditFilter, p Page) ([]AuditEntry, int, error)
}

// AuditFilter narrows an audit list. Its zero value matches every entry.
// Set fields must all match.
type AuditFilter struct {
	// Since keeps the entries written at or after it. Zero is no limit.
	Since time.Time
	// Actor keeps one actor's entries, compared exactly, such as
	// "user:derek".
	Actor string
	// Entity keeps the entries whose operation is that entity's, the part
	// before the first dot, such as "binding" for "binding.create".
	Entity string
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

// Page is one page of a list: Offset rows are skipped and at most Limit are
// returned. Limit must be positive.
type Page struct {
	Offset, Limit int
}

// BindingFilter narrows ListBindings. Its zero value matches every binding.
// Set fields must all match.
type BindingFilter struct {
	// Role is a role name.
	Role string
	// MemberType and MemberID match the binding's member. Both or neither
	// are set.
	MemberType engine.MemberType
	MemberID   string
	// TenantScope keeps tenant-scoped bindings only. It and Kind are never
	// both set.
	TenantScope bool
	// Kind and ResourceID keep the bindings on one resource. Both or neither
	// are set.
	Kind, ResourceID string
}
