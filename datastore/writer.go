package datastore

import (
	"context"
	"errors"

	"github.com/galaxy-io/latchkey/engine"
)

// Write errors. Each maps to one Connect code.
var (
	ErrNotFound = errors.New("datastore: not found")      // NotFound
	ErrConflict = errors.New("datastore: already exists") // AlreadyExists
	ErrInvalid  = errors.New("datastore: invalid")        // InvalidArgument: a name, id, kind or scope the store cannot accept
	ErrInUse    = errors.New("datastore: in use")         // FailedPrecondition: roles or bindings still depend on it
	ErrReadOnly = errors.New("datastore: read only")      // FailedPrecondition: built in, or managed by directory sync
)

// Writer changes policy. Each Write method runs fn in one transaction and
// returns the revision after it. If fn changed anything, the store bumps the
// revision, writes one audit entry per change and, on Postgres, sends
// NOTIFY, all in that transaction. A no-op writes nothing and returns the
// current revision. Writers to one tenant run one at a time.
//
// The write fails, and changes nothing, if fn returns an error or if any
// transaction method returned one, even one fn ignored. fn must not call
// the store itself.
type Writer interface {
	// EnsureTenant provisions a tenant with Everyone -> Viewer, and Admin
	// for firstAdmin when set. A no-op when the tenant exists. ErrInvalid for
	// a tenant id ValidTenantID refuses or a firstAdmin that is not a subject.
	EnsureTenant(ctx context.Context, tenantID string, firstAdmin *engine.Subject, actor Actor) (created bool, revision uint64, err error)
	// WriteTenant returns ErrTenantNotProvisioned for a tenant EnsureTenant
	// has not provisioned.
	WriteTenant(ctx context.Context, tenantID string, actor Actor, fn func(TenantTx) error) (uint64, error)
	// WriteInstance writes domains and kinds against the instance revision.
	WriteInstance(ctx context.Context, actor Actor, fn func(InstanceTx) error) (uint64, error)
	// SaveJITSubject saves a just-in-time user. It changes no decision, so it
	// bumps nothing and is not audited. ErrInvalid for anything but a user,
	// and ErrTenantNotProvisioned as for WriteTenant.
	SaveJITSubject(ctx context.Context, tenantID string, s engine.Subject) error
}

// DirectoryWriter runs directory sync writes, with Writer's revision rule.
// It returns ErrTenantNotProvisioned as WriteTenant does.
type DirectoryWriter interface {
	WriteDirectory(ctx context.Context, tenantID string, actor Actor, fn func(DirectoryTx) error) (uint64, error)
}

// TenantTx is a management write. Roles are referenced by name, as in the
// API. Every method returns ErrNotFound for something it names that does not
// exist, unless noted.
type TenantTx interface {
	// CreateRole returns ErrConflict for a taken or built-in name, and
	// ErrInvalid for a permission on an unknown, retired, admin-only or
	// latchkey kind.
	CreateRole(ctx context.Context, r RoleSpec) (Role, error)
	// UpdateRole replaces a custom role's description and permissions; it
	// does not rename. ErrReadOnly for a built-in role. A resource binding
	// the new permissions grant nothing on stays, and denies.
	UpdateRole(ctx context.Context, name string, r RoleSpec) (Role, error)
	// DeleteRole returns ErrReadOnly for a built-in role, and ErrInUse while
	// the role has bindings.
	DeleteRole(ctx context.Context, name string) error

	// CreateBinding returns the existing binding when it already exists. It
	// returns ErrInvalid for a member that does not exist, or for a new
	// binding whose scope the role can never grant on.
	CreateBinding(ctx context.Context, b BindingSpec) (Binding, error)
	DeleteBinding(ctx context.Context, bindingID string) error
	// PurgeResource deletes a deleted resource's bindings and returns how
	// many. An unknown kind or resource purges nothing.
	PurgeResource(ctx context.Context, kind, resourceID string) (int, error)

	// Group writes return ErrReadOnly for directory groups and Everyone.
	CreateGroup(ctx context.Context, name string) (Group, error)
	RenameGroup(ctx context.Context, groupID, name string) (Group, error)
	// DeleteGroup returns ErrInUse while the group has bindings.
	DeleteGroup(ctx context.Context, groupID string) error
	// AddMembers and RemoveMembers skip subjects already in, or not in, the
	// group. Every added subject must exist.
	AddMembers(ctx context.Context, groupID string, subjects []engine.Subject) error
	RemoveMembers(ctx context.Context, groupID string, subjects []engine.Subject) error

	// AddSubject returns ErrConflict for a subject that exists, however it
	// was added.
	AddSubject(ctx context.Context, s SubjectSpec) (Subject, error)
	// SetSubjectActive returns ErrReadOnly for a directory subject.
	SetSubjectActive(ctx context.Context, s engine.Subject, active bool) (Subject, error)
}

// DirectoryTx is a directory sync write, keyed by the directory's ids. A
// change older than the stored version is skipped, so reordered events
// converge. A subject has one stored version, and a group one for its name,
// its deletion and its membership together. A change at or past the stored
// version stores its version even when it alters nothing, so an older
// change that arrives later is still skipped. Each method reports whether
// it changed anything; only a change bumps the revision and is audited.
//
// Directory sync owns what it writes: a subject it upserts or deactivates
// becomes a directory subject, whatever added it first.
type DirectoryTx interface {
	// UpsertSubject returns ErrInvalid for a subject that is not a user or a
	// service with an id.
	UpsertSubject(ctx context.Context, s SubjectSpec, active bool, version int64) (bool, error)
	// DeactivateSubject stores an unknown subject as inactive, so a user the
	// directory removed is never treated as an active just-in-time user.
	DeactivateSubject(ctx context.Context, s engine.Subject, version int64) (bool, error)
	// UpsertGroup creates, renames or restores a deleted directory group. It
	// returns ErrInvalid for an empty external id or a bad name, ErrConflict
	// for a name another directory group or Everyone holds, and
	// ErrReadOnly for an external id held by a group not synced from the
	// directory.
	UpsertGroup(ctx context.Context, externalID, name string, version int64) (bool, error)
	// DeleteGroup soft-deletes: the group grants nothing and loses its
	// members, but keeps its bindings, so a recreated group gets them back.
	// An unknown group deletes nothing.
	DeleteGroup(ctx context.Context, externalID string, version int64) (bool, error)
	// AddMember returns ErrNotFound for an unknown or deleted group, or a
	// subject that does not exist.
	AddMember(ctx context.Context, groupExternalID string, s engine.Subject, version int64) (bool, error)
	// RemoveMember removes nothing from an unknown or deleted group.
	RemoveMember(ctx context.Context, groupExternalID string, s engine.Subject, version int64) (bool, error)
	// ReplaceMembers sets a group's whole membership, applied and audited as
	// a diff. It returns ErrNotFound as AddMember does.
	ReplaceMembers(ctx context.Context, groupExternalID string, subjects []engine.Subject, version int64) (added, removed int, err error)
}

// InstanceTx writes the domains and kinds every tenant shares. The API
// checks the caller owns the domain before writing.
type InstanceTx interface {
	// SetDomainOwners records owners from LATCHKEY_DOMAINS, creating
	// domains it has not seen. Domains not listed are left alone.
	SetDomainOwners(ctx context.Context, owners map[string]engine.Subject) error
	// RegisterDomain applies a push. Pushes are additive: kinds and actions
	// stay until retired. A version older than the newest seen changes
	// nothing, and a newer version with no kind changes is recorded without
	// a revision bump. It returns ErrNotFound for a domain with no owner;
	// ErrInvalid for a kind it cannot accept, a kind or action it both pushes
	// and retires, or retiring every action of a kind; and ErrInUse when a
	// custom role names a retired action, a role or binding names a retired
	// kind, or a kind with resource bindings stops being resource scoped. A
	// binding whose role no longer grants anything on its kind stays, and
	// denies.
	RegisterDomain(ctx context.Context, d DomainSpec) (changed bool, newestVersion string, err error)
	// RetireKind and RestoreKind are the operator's override: they skip the
	// in-use checks, and checks on a retired kind fail closed.
	RetireKind(ctx context.Context, kind string) error
	RestoreKind(ctx context.Context, kind string) error
}

// Actor is who made a write, recorded in the audit log.
type Actor struct {
	ID           string
	Impersonator string // set when staff act as the subject
}

// RoleSpec is a custom role to write.
type RoleSpec struct {
	Name        string
	Description string
	Permissions []engine.Permission
}

// Role is a stored role. Role.Builtin reports a built-in one.
type Role struct {
	engine.Role
}

// BindingSpec is a binding to write. Empty Kind and ResourceID mean tenant scope.
type BindingSpec struct {
	Role       string
	MemberType engine.MemberType
	MemberID   string
	Kind       string
	ResourceID string
}

// Binding is a stored binding, with its role's name. Who created it and
// when are on engine.Binding, so the snapshot carries them.
type Binding struct {
	engine.Binding
	Role string
}

// Group is a stored group. Its source and external id are on engine.Group,
// so the snapshot carries them.
type Group struct {
	engine.Group
}

// SubjectSpec is a subject to write.
type SubjectSpec struct {
	Subject     engine.Subject
	DisplayName string
	Email       string
}

// Subject is a stored subject. Its source, display name and email are on
// engine.SubjectRecord, so the snapshot carries them.
type Subject struct {
	engine.SubjectRecord
}

// DomainSpec is one push from a product's SDK.
type DomainSpec struct {
	Name           string
	Version        string // semver of the pushing build
	Kinds          []engine.Kind
	RetiredKinds   []string
	RetiredActions map[string][]engine.Action // kind to actions it no longer supports
	DisplayName    string                     // empty keeps the stored one
	LogoURL        string                     // empty keeps the stored one
}
