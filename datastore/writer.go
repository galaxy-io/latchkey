package datastore

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/galaxy-io/latchkey/engine"
)

// Write errors. Each maps to one Connect code.
var (
	ErrNotFound  = errors.New("datastore: not found")      // NotFound
	ErrConflict  = errors.New("datastore: already exists") // AlreadyExists
	ErrInvalid   = errors.New("datastore: invalid")        // InvalidArgument: a name, id, kind or scope the store cannot accept
	ErrInUse     = errors.New("datastore: in use")         // FailedPrecondition: roles or bindings still depend on it
	ErrReadOnly  = errors.New("datastore: read only")      // FailedPrecondition: built in, or managed by directory sync
	ErrLastAdmin = errors.New("datastore: last admin")     // FailedPrecondition: the write would leave the tenant with no Admin
	ErrStale     = errors.New("datastore: stale")          // Aborted: what the caller read has changed since
	ErrNotOwner  = errors.New("datastore: not the owner")  // PermissionDenied: not the stored owner of the domain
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
	// EnsureTenant provisions a tenant with Everyone -> Viewer, Admin for
	// firstAdmin when set, and each starting group with its role. A no-op when
	// the tenant exists. ErrInvalid for a tenant id ValidTenantID refuses, a
	// firstAdmin that is not a subject or a group with no external id, and
	// ErrNotFound for a role that is not built in.
	EnsureTenant(ctx context.Context, tenantID string, firstAdmin *engine.Subject, actor Actor, groups ...StartingGroup) (created bool, revision uint64, err error)
	// EnsureAdmin binds admin as Admin of a tenant that has none, adding it as
	// a manual subject when it is new, and reports whether it bound. A tenant
	// that has an Admin is left alone. It returns ErrTenantNotProvisioned as
	// WriteTenant does, and ErrInvalid for anything but a user or service with
	// an id, or for a subject that is inactive, since binding it would still
	// leave no Admin.
	EnsureAdmin(ctx context.Context, tenantID string, admin engine.Subject, actor Actor) (bound bool, revision uint64, err error)
	// WriteTenant returns ErrTenantNotProvisioned for a tenant EnsureTenant
	// has not provisioned. It returns ErrLastAdmin, and writes nothing, when
	// the tenant had an Admin before fn and has none after it, as
	// TenantReadTx.IsAdmin counts them. A tenant that had no Admin, such as
	// one provisioned without a first Admin, can still be written.
	WriteTenant(ctx context.Context, tenantID string, actor Actor, fn func(TenantTx) error) (uint64, error)
	// WriteInstance writes domains and kinds against the instance revision.
	WriteInstance(ctx context.Context, actor Actor, fn func(InstanceTx) error) (uint64, error)
	// SaveJITSubject saves a just-in-time user and reports whether it was
	// new. A user already saved is left as it is. It changes no decision, so
	// it bumps nothing and is not audited. ErrInvalid for anything but a
	// user, and ErrTenantNotProvisioned as for WriteTenant.
	SaveJITSubject(ctx context.Context, tenantID string, s engine.Subject) (saved bool, err error)
}

// DirectoryWriter runs directory sync writes, with Writer's revision rule:
// one transaction, one bump, the audit entries for what changed, one NOTIFY,
// and nothing at all for a no-op. It returns ErrTenantNotProvisioned as
// WriteTenant does. It is not held to the last-Admin guard, since the
// directory is the source of truth.
type DirectoryWriter interface {
	WriteDirectory(ctx context.Context, tenantID string, actor Actor, fn func(DirectoryTx) error) (uint64, error)
}

// TenantTx is a management write. Roles are referenced by name, as in the
// API. Every method returns ErrNotFound for something it names that does not
// exist, unless noted. Its reads see the transaction's own changes, so a
// write can check its caller in the transaction it writes in.
type TenantTx interface {
	TenantReadTx

	// CreateRole returns ErrConflict for a taken or built-in name, and
	// ErrInvalid for a permission on an unknown, retired, admin-only or
	// latchkey kind.
	CreateRole(ctx context.Context, r RoleSpec) (Role, error)
	// UpdateRole replaces a custom role's description and permissions. It
	// does not rename. ErrReadOnly for a built-in role, ErrInvalid for an
	// empty etag, and ErrStale unless etag is the role's ETag, so an update
	// made from an old read is refused. A resource binding the new
	// permissions grant nothing on stays, and denies.
	UpdateRole(ctx context.Context, name string, r RoleSpec, etag string) (Role, error)
	// DeleteRole returns ErrReadOnly for a built-in role, and ErrInUse while
	// the role has bindings.
	DeleteRole(ctx context.Context, name string) error

	// CreateBinding returns the existing binding when it already exists. It
	// returns ErrInvalid for a member that does not exist, or for a new
	// binding whose scope the role can never grant on.
	CreateBinding(ctx context.Context, b BindingSpec) (Binding, error)
	DeleteBinding(ctx context.Context, bindingID string) error
	// PurgeResource deletes a deleted resource's bindings and returns how
	// many. owner must be the owner of the kind's domain as the database
	// last recorded it, read in the same transaction, or it returns
	// ErrNotOwner, also for a kind whose domain has no owner. Within a
	// domain, an unknown kind or resource purges nothing. Every server
	// records its LATCHKEY_DOMAINS when it starts, so this narrows a rolling
	// owner change to the servers that started last, but does not replace
	// the caller's own check against its configuration.
	PurgeResource(ctx context.Context, owner engine.Subject, kind, resourceID string) (int, error)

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
	// UpdateSubject replaces a subject's display name and email, keeping its
	// source and active flag. ErrNotFound for an unknown subject, ErrReadOnly
	// for a directory or SCIM subject. A change to nothing is not audited.
	UpdateSubject(ctx context.Context, s SubjectSpec) (Subject, error)
}

// DirectoryTx is a directory sync write, keyed by the directory's ids.
//
// Every subject and every group stores one version, the version of the
// newest change applied to it. A group's version covers its name, its
// deletion and its members. A subject or group directory sync has not
// written has no version, which is older than any. Every method:
//   - returns ErrInvalid for a version below 1 or any other malformed
//     argument, whatever is stored.
//   - returns DirectoryStale, and changes nothing, for a version older than
//     the stored one. That comes before any check on stored state, so a
//     late copy of an old change never fails on what has changed since.
//   - otherwise raises the stored version to version, even when nothing
//     else changes.
//   - returns DirectoryApplied only when it changed something a check or a
//     reader can see, and DirectoryUnchanged otherwise.
//
// Groups are found by external id among directory groups, deleted ones
// included, so no method reaches a manual group or Everyone. Directory
// subjects are users. Members may be users or services.
type DirectoryTx interface {
	// UpsertSubject creates the user, or sets its active flag, display name
	// and email, and makes it a directory subject whatever its source was.
	// An empty display name or email clears the stored one. Bindings and
	// memberships stay. ErrInvalid for anything but a user with an id.
	UpsertSubject(ctx context.Context, s SubjectSpec, active bool, version int64) (DirectoryOutcome, error)
	// DeactivateSubject sets the user inactive and makes it a directory
	// subject, keeping its bindings and memberships. A user never seen is
	// stored inactive, so a check cannot create it active. ErrInvalid as
	// for UpsertSubject.
	DeactivateSubject(ctx context.Context, s engine.Subject, version int64) (DirectoryOutcome, error)
	// UpsertGroup creates the group with a new id, renames it, or restores
	// a deleted one with no members. A group stored deleted at this very
	// version is unchanged instead, so a call that creates and then deletes
	// it can be sent again. The name is stored as sent, and two directory
	// groups may share one. ErrInvalid for an empty external id or name.
	UpsertGroup(ctx context.Context, externalID, name string, version int64) (DirectoryOutcome, error)
	// DeleteGroup soft-deletes the group and removes its members. It grants
	// nothing but keeps its bindings. An unknown group is unchanged.
	// ErrInvalid for an empty external id.
	DeleteGroup(ctx context.Context, externalID string, version int64) (DirectoryOutcome, error)
	// AddMember adds an existing subject, active or not. ErrNotFound for an
	// unknown or deleted group, and for a subject that does not exist. A
	// group deleted at this very version is unchanged instead, so a call
	// that adds and then deletes can be sent again.
	AddMember(ctx context.Context, groupExternalID string, s engine.Subject, version int64) (DirectoryOutcome, error)
	// RemoveMember never returns ErrNotFound. An unknown group is unchanged.
	// A deleted group, a subject that is not a member and one that does not
	// exist are unchanged and still raise the group's version.
	RemoveMember(ctx context.Context, groupExternalID string, s engine.Subject, version int64) (DirectoryOutcome, error)
	// ReplaceMembers sets the group's whole membership and reports how many
	// subjects it added and removed, or stale and nothing else. A subject
	// listed twice counts once. ErrNotFound and the deleted group are as
	// for AddMember, for the group and for every listed subject.
	ReplaceMembers(ctx context.Context, groupExternalID string, subjects []engine.Subject, version int64) (added, removed int, stale bool, err error)
	// Load reads the stored state of everything refs names in a few
	// statements, whatever its size, so the changes that follow read nothing
	// more. It is optional and changes no result: a change reads whatever was
	// not loaded.
	Load(ctx context.Context, refs DirectoryRefs) error
}

// DirectoryRefs names what a batch of changes will touch.
type DirectoryRefs struct {
	Subjects []engine.Subject
	Groups   []string          // external ids
	Members  []DirectoryMember // memberships to be added or removed
}

// DirectoryMember is one membership, by the directory's group id.
type DirectoryMember struct {
	Group   string // external id
	Subject engine.Subject
}

// DirectoryOutcome is what one directory change did.
type DirectoryOutcome int

// Directory outcomes.
const (
	DirectoryUnchanged DirectoryOutcome = iota // applied, and nothing a reader can see changed
	DirectoryApplied                           // changed something
	DirectoryStale                             // older than the stored version, dropped
)

// Change is one change of a write, as its audit entry records it.
type Change struct {
	Operation string
	// Before and After are JSON objects, nil where the change has none.
	Before, After []byte
}

// InstanceTx writes the domains and kinds every tenant shares. The API
// checks the caller owns the domain before writing.
type InstanceTx interface {
	// SetDomainOwners records owners from LATCHKEY_DOMAINS, creating
	// domains it has not seen. Domains not listed are left alone.
	SetDomainOwners(ctx context.Context, owners map[string]engine.Subject) error
	// SetDomainDBRole records the Postgres role whose transactions may call
	// purge_resource on the domain's kinds, from embedded mode's
	// configuration. An empty role clears it. It returns ErrNotFound for a
	// domain with no owner, ErrInvalid for a role with blank edges, and
	// ErrConflict for a role another domain has, since a role purges for one
	// domain only.
	SetDomainDBRole(ctx context.Context, domain, role string) error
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
	// Changes returns what the transaction has changed so far, in order,
	// as a commit audits it.
	Changes() ([]Change, error)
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
	Description string
}

// ETag names the role and its description and permissions, in any order,
// so a caller can tell whether the role is still the one it read. A role
// deleted and made again under the same name is another role.
func (r Role) ETag() string {
	perms := append([]engine.Permission{}, r.Permissions...) // never nil, so no permissions always reads the same
	slices.SortFunc(perms, func(a, b engine.Permission) int {
		return cmp.Or(cmp.Compare(a.KindPattern, b.KindPattern), cmp.Compare(a.Action, b.Action))
	})
	// Marshaling strings and structs of strings cannot fail.
	content, _ := json.Marshal(struct {
		ID, Description string
		Permissions     []engine.Permission
	}{r.ID, r.Description, perms})
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

// BindingSpec is a binding to write. Empty Kind and ResourceID mean tenant scope.
type BindingSpec struct {
	Role       string
	MemberType engine.MemberType
	MemberID   string
	Kind       string
	ResourceID string
}

// Binding is a stored binding.
type Binding struct {
	engine.Binding
	Role      string
	CreatedBy string
	CreatedAt time.Time
}

// GroupSource says who manages a group.
type GroupSource string

// Group sources.
const (
	GroupManual    GroupSource = "manual"
	GroupDirectory GroupSource = "directory"
	GroupSCIM      GroupSource = "scim"
	GroupBuiltin   GroupSource = "builtin"
)

// Group is a stored group.
type Group struct {
	engine.Group
	Source     GroupSource
	ExternalID string
}

// StartingGroup is an empty directory group a new tenant starts with, bound
// to a built-in role. It is named after its external id until the directory
// names it, and any directory change applies to it.
type StartingGroup struct {
	ExternalID string
	Role       string
}

// SubjectSource says how a subject was added.
type SubjectSource string

// Subject sources.
const (
	SubjectJIT       SubjectSource = "jit"
	SubjectManual    SubjectSource = "manual"
	SubjectDirectory SubjectSource = "directory"
	SubjectSCIM      SubjectSource = "scim"
)

// SubjectSpec is a subject to write.
type SubjectSpec struct {
	Subject     engine.Subject
	DisplayName string
	Email       string
}

// Subject is a stored subject.
type Subject struct {
	engine.SubjectRecord
	Source      SubjectSource
	DisplayName string
	Email       string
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
