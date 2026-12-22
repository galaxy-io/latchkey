// Package write holds the write rules both datastores share: validation,
// no-op detection, and the revision bump, audit entries and notification
// around every write. Each backend supplies Queries over its own
// transaction, so a rule is written once and both backends keep it.
package write

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/engine"
)

// Queries are one backend's reads and writes inside one transaction. Ids are
// canonical; a lookup that finds nothing returns false, not an error.
type Queries interface {
	// Revisions, audit and notification.
	LockTenant(ctx context.Context, tenant string) (revision int64, found bool, err error)
	BumpTenant(ctx context.Context, tenant string) (int64, error)
	InsertTenant(ctx context.Context, tenant string) (inserted bool, err error)
	LockInstance(ctx context.Context) (int64, error)
	BumpInstance(ctx context.Context) (int64, error)
	// InsertAudits appends entries in slice order.
	InsertAudits(ctx context.Context, entries []Audit) error
	Notify(ctx context.Context, payload string) error

	// Domains and kinds. Only exact kind names count as in use; a wildcard
	// role depends on no one kind.
	GetDomain(ctx context.Context, name string) (Domain, bool, error)
	UpsertDomainOwner(ctx context.Context, name string, owner engine.Subject) error
	SetDomainDBRole(ctx context.Context, name, role string) error // "" stores NULL
	DomainWithDBRole(ctx context.Context, role string) (name string, found bool, err error)
	SetDomainVersion(ctx context.Context, name, version string) error
	SetDomainDisplay(ctx context.Context, name, displayName, logoURL string) error
	GetKind(ctx context.Context, name string) (engine.Kind, bool, error)
	UpsertKind(ctx context.Context, domain string, k engine.Kind) error
	SetKindRetired(ctx context.Context, name string, retired bool) error
	ActionInUse(ctx context.Context, kind string, a engine.Action) (bool, error)
	KindInUse(ctx context.Context, kind string) (bool, error)
	KindHasBindings(ctx context.Context, kind string) (bool, error)

	// Roles: a tenant's custom roles, and the built-ins by name. Replace and
	// delete only touch the tenant's own roles.
	GetRole(ctx context.Context, tenant, name string) (datastore.Role, bool, error)
	InsertRole(ctx context.Context, tenant string, r datastore.Role, createdBy string) error
	ReplaceRole(ctx context.Context, tenant string, r datastore.Role) error
	DeleteRole(ctx context.Context, tenant, id string) error
	RoleHasBindings(ctx context.Context, tenant, id string) (bool, error)

	// Bindings. FindBinding matches everything but the id.
	FindBinding(ctx context.Context, tenant string, b engine.Binding) (datastore.Binding, bool, error)
	InsertBinding(ctx context.Context, tenant string, b engine.Binding, createdBy string) (datastore.Binding, error)
	DeleteBinding(ctx context.Context, tenant, id string) (datastore.Binding, bool, error)
	PurgeResource(ctx context.Context, tenant, kind, resourceID string) (purged int64, err error)

	// Groups and memberships.
	GetGroup(ctx context.Context, tenant, id string) (datastore.Group, bool, error)
	ManualGroupNamed(ctx context.Context, tenant, name string) (bool, error)
	InsertGroup(ctx context.Context, tenant string, g datastore.Group) error
	RenameGroup(ctx context.Context, tenant, id, name string) error
	DeleteGroup(ctx context.Context, tenant, id string) error
	GroupHasBindings(ctx context.Context, tenant, id string) (bool, error)
	AddMember(ctx context.Context, tenant, groupID string, s engine.Subject) (added bool, err error)
	RemoveMember(ctx context.Context, tenant, groupID string, s engine.Subject) (removed bool, err error)

	// Subjects.
	GetSubject(ctx context.Context, tenant string, s engine.Subject) (datastore.Subject, bool, error)
	InsertSubject(ctx context.Context, tenant string, s datastore.Subject) (inserted bool, err error)
	SetSubjectActive(ctx context.Context, tenant string, s engine.Subject, active bool) error
	SetSubjectDetails(ctx context.Context, tenant string, s engine.Subject, displayName, email string) error

	// Directory sync. Each set call takes any number of rows, and Postgres
	// answers each in one statement. A directory group is found by external
	// id among directory groups, deleted or not. No call is given the same
	// row twice.
	//
	// DirectorySubjects returns those of subjects that exist, any source.
	DirectorySubjects(ctx context.Context, tenant string, subjects []engine.Subject) ([]DirectorySubject, error)
	// DirectoryGroups returns the directory groups with those external ids.
	DirectoryGroups(ctx context.Context, tenant string, externalIDs []string) ([]DirectoryGroup, error)
	// Memberships returns those of members that exist.
	Memberships(ctx context.Context, tenant string, members []Membership) ([]Membership, error)
	// PutDirectorySubjects inserts or updates users as directory subjects.
	PutDirectorySubjects(ctx context.Context, tenant string, subjects []DirectorySubject) error
	// PutDirectoryGroups inserts or updates directory groups by id: name,
	// version and deletion. A group deleted again keeps when it was deleted,
	// and a restored one is no longer deleted.
	PutDirectoryGroups(ctx context.Context, tenant string, groups []DirectoryGroup) error
	// ClearGroupMembers deletes every member of the groups.
	ClearGroupMembers(ctx context.Context, tenant string, groupIDs []string) error
	AddMembers(ctx context.Context, tenant string, members []Membership) error
	RemoveMembers(ctx context.Context, tenant string, members []Membership) error
	// GroupMembers lists every member, ordered by type and id.
	GroupMembers(ctx context.Context, tenant, groupID string) ([]engine.Subject, error)

	// Management reads. Each list returns one page and the total. Ids are
	// canonical, and a lookup that finds nothing returns false.
	TenantRevision(ctx context.Context, tenant string) (revision int64, found bool, err error)
	IsAdmin(ctx context.Context, tenant string, s engine.Subject) (bool, error)
	HasAdmin(ctx context.Context, tenant string) (bool, error)
	ListRoles(ctx context.Context, tenant string, p datastore.Page) ([]datastore.Role, int, error)
	ListBindings(ctx context.Context, tenant string, f datastore.BindingFilter, p datastore.Page) ([]datastore.Binding, int, error)
	ListGroups(ctx context.Context, tenant, search string, p datastore.Page) ([]datastore.Group, int, error)
	ListGroupMembers(ctx context.Context, tenant, groupID string, p datastore.Page) ([]engine.Subject, int, error)
	ListActiveUsers(ctx context.Context, tenant string, p datastore.Page) ([]engine.Subject, int, error)
	ListSubjects(ctx context.Context, tenant, search string, p datastore.Page) ([]datastore.Subject, int, error)
	// ListTenantAudit lists a tenant's audit entries, newest first.
	ListTenantAudit(ctx context.Context, tenant string, f datastore.AuditFilter, p datastore.Page) ([]datastore.AuditEntry, int, error)
	// ListInstanceAudit lists the instance-level audit entries, those no
	// tenant's write made, newest first.
	ListInstanceAudit(ctx context.Context, f datastore.AuditFilter, p datastore.Page) ([]datastore.AuditEntry, int, error)
}

// Audit is one audit log entry.
type Audit struct {
	TenantID      string // empty for an instance write
	Revision      int64
	Actor         string
	Impersonator  string
	Operation     string
	Before, After []byte // a JSON object; nil when absent
}

// Domain is a stored domain.
type Domain struct {
	Name          string
	Owner         engine.Subject
	NewestVersion string // empty before the first push
	DisplayName   string // empty shows the name as it is
	LogoURL       string // empty shows no logo
	DBRole        string // empty unless a product embeds Latchkey on Postgres
}

// DirectorySubject is a stored subject and its directory version, 0 when
// none is stored.
type DirectorySubject struct {
	datastore.Subject
	Version int64
}

// DirectoryGroup is a stored directory group and its version.
type DirectoryGroup struct {
	datastore.Group
	Version int64
	Deleted bool
	// KeepDeletedAt keeps the stored deletion time of a group that was
	// deleted when read and is still deleted. Any other deleted group is
	// stamped with the time of the write.
	KeepDeletedAt bool
}

// Membership is one subject's membership of a group, by group id.
type Membership struct {
	GroupID string
	Subject engine.Subject
}

// change is one recorded change, audited when the write commits.
type change struct {
	op            string
	before, after any
}

// txState is what a transaction collects: its changes, and the first error
// any of its methods returned.
type txState struct {
	changes []change
	err     error
}

func (s *txState) record(op string, before, after any) {
	s.changes = append(s.changes, change{op: op, before: before, after: after})
}

// track keeps the first error a method returns. Every method defers it, so
// a write fails when any method failed, even if fn ignored the error. A
// method may have changed rows before failing, and SQLite, unlike Postgres,
// keeps a transaction usable after a failed statement.
func (s *txState) track(err error) {
	if err != nil && s.err == nil {
		s.err = err
	}
}

// scope is what a write bumps and where it notifies: one tenant, or the
// instance.
type scope struct {
	tenant  string // empty for the instance
	channel string
	bump    func(context.Context) (int64, error)
}

func tenantScope(q Queries, tenant string) scope {
	return scope{tenant: tenant, channel: tenant, bump: func(ctx context.Context) (int64, error) {
		return q.BumpTenant(ctx, tenant)
	}}
}

func instanceScope(q Queries) scope {
	return scope{channel: "instance", bump: q.BumpInstance}
}

// Writer implements datastore.Writer over one backend's transactions. Each
// store embeds it, so the write rules live here once.
type Writer struct {
	run func(ctx context.Context, fn func(Queries) error) error
}

var _ datastore.Writer = Writer{}

// NewWriter returns a Writer that runs each write through run, which must
// call fn in one transaction and commit only when fn returns nil.
func NewWriter(run func(ctx context.Context, fn func(Queries) error) error) Writer {
	return Writer{run: run}
}

// EnsureTenant provisions a tenant; see datastore.Writer.
func (w Writer) EnsureTenant(ctx context.Context, tenantID string, firstAdmin *engine.Subject, actor datastore.Actor, groups ...datastore.StartingGroup) (bool, uint64, error) {
	var (
		created bool
		rev     uint64
	)
	err := w.run(ctx, func(q Queries) error {
		var err error
		created, rev, err = ensureTenant(ctx, q, tenantID, firstAdmin, actor, groups)
		return err
	})
	if err != nil {
		return false, 0, err
	}
	return created, rev, nil
}

// EnsureAdmin gives a tenant with no Admin one, as datastore.Writer says.
func (w Writer) EnsureAdmin(ctx context.Context, tenantID string, admin engine.Subject, actor datastore.Actor) (bool, uint64, error) {
	var (
		bound bool
		rev   uint64
	)
	err := w.run(ctx, func(q Queries) error {
		var err error
		bound, rev, err = ensureAdmin(ctx, q, tenantID, admin, actor)
		return err
	})
	if err != nil {
		return false, 0, err
	}
	return bound, rev, nil
}

// WriteTenant runs fn as one tenant write; see datastore.Writer.
func (w Writer) WriteTenant(ctx context.Context, tenantID string, actor datastore.Actor, fn func(datastore.TenantTx) error) (uint64, error) {
	return w.revision(ctx, func(q Queries) (uint64, error) {
		return writeTenant(ctx, q, tenantID, actor, fn)
	})
}

// WriteInstance runs fn as one write to the shared domains and kinds.
func (w Writer) WriteInstance(ctx context.Context, actor datastore.Actor, fn func(datastore.InstanceTx) error) (uint64, error) {
	return w.revision(ctx, func(q Queries) (uint64, error) {
		return writeInstance(ctx, q, actor, fn)
	})
}

// SaveJITSubject saves a just-in-time user; see datastore.Writer.
func (w Writer) SaveJITSubject(ctx context.Context, tenantID string, s engine.Subject) (saved bool, err error) {
	err = w.run(ctx, func(q Queries) error {
		saved, err = saveJITSubject(ctx, q, tenantID, s)
		return err
	})
	return saved && err == nil, err
}

// revision runs fn in one transaction and returns its revision, or zero
// when the transaction fails.
func (w Writer) revision(ctx context.Context, fn func(Queries) (uint64, error)) (uint64, error) {
	var rev uint64
	err := w.run(ctx, func(q Queries) error {
		var err error
		rev, err = fn(q)
		return err
	})
	if err != nil {
		return 0, err
	}
	return rev, nil
}

func writeTenant(ctx context.Context, q Queries, tenantID string, actor datastore.Actor, fn func(datastore.TenantTx) error) (uint64, error) {
	rev, err := lockTenant(ctx, q, tenantID)
	if err != nil {
		return 0, err
	}
	// The last-Admin guard compares the tenant before and after fn, so a
	// write may hand Admin over within itself.
	hadAdmin, err := q.HasAdmin(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	tx := &tenantTx{readTx: readTx{q: q, tenant: tenantID}, actor: actor}
	if err := fn(tx); err != nil {
		return 0, err
	}
	if tx.err != nil {
		return 0, tx.err
	}
	if hadAdmin {
		hasAdmin, err := q.HasAdmin(ctx, tenantID)
		if err != nil {
			return 0, err
		}
		if !hasAdmin {
			return 0, fmt.Errorf("%w: the write would leave tenant %s with no Admin", datastore.ErrLastAdmin, tenantID)
		}
	}
	return finish(ctx, q, tenantScope(q, tenantID), rev, actor, tx.changes)
}

func writeInstance(ctx context.Context, q Queries, actor datastore.Actor, fn func(datastore.InstanceTx) error) (uint64, error) {
	rev, err := q.LockInstance(ctx)
	if err != nil {
		return 0, err
	}
	tx := &instanceTx{q: q}
	if err := fn(tx); err != nil {
		return 0, err
	}
	if tx.err != nil {
		return 0, tx.err
	}
	return finish(ctx, q, instanceScope(q), rev, actor, tx.changes)
}

// saveJITSubject saves a just-in-time user without bumping or auditing, and
// reports whether it inserted one.
func saveJITSubject(ctx context.Context, q Queries, tenantID string, s engine.Subject) (bool, error) {
	if s.Type != engine.User || s.ID == "" {
		return false, fmt.Errorf("%w: only users are saved just in time, got %v", datastore.ErrInvalid, s)
	}
	// A user already saved needs nothing, and must not take the tenant's
	// lock: a saved user stays unseen in the snapshot until the tenant next
	// reloads, so callers save it again from time to time.
	if datastore.ValidTenantID(tenantID) {
		if _, found, err := q.GetSubject(ctx, tenantID, s); err != nil || found {
			return false, err
		}
	}
	if _, err := lockTenant(ctx, q, tenantID); err != nil {
		return false, err
	}
	return q.InsertSubject(ctx, tenantID, datastore.Subject{
		SubjectRecord: engine.SubjectRecord{Subject: s, Active: true},
		Source:        datastore.SubjectJIT,
	})
}

// ensureTenant provisions a tenant, or returns its revision if it exists.
func ensureTenant(ctx context.Context, q Queries, tenantID string, firstAdmin *engine.Subject, actor datastore.Actor, groups []datastore.StartingGroup) (bool, uint64, error) {
	if !datastore.ValidTenantID(tenantID) {
		return false, 0, fmt.Errorf("%w: tenant id %q", datastore.ErrInvalid, tenantID)
	}
	if firstAdmin != nil {
		if err := checkSubject(*firstAdmin); err != nil {
			return false, 0, err
		}
	}
	inserted, err := q.InsertTenant(ctx, tenantID)
	if err != nil {
		return false, 0, err
	}
	if !inserted {
		rev, _, err := q.LockTenant(ctx, tenantID)
		if err != nil {
			return false, 0, err
		}
		return false, policy.Revision(rev), nil
	}
	tx := &tenantTx{readTx: readTx{q: q, tenant: tenantID}, actor: actor}
	if err := tx.provision(ctx, firstAdmin); err != nil {
		return false, 0, err
	}
	if err := tx.startGroups(ctx, groups); err != nil {
		return false, 0, err
	}
	rev, err := finish(ctx, q, tenantScope(q, tenantID), 0, actor, tx.changes)
	if err != nil {
		return false, 0, err
	}
	return true, rev, nil
}

// ensureAdmin binds admin as Admin when the tenant has none, and reports
// whether it did. It checks for an Admin again after the bind, so a subject
// that cannot be one, such as an inactive one, binds nothing.
func ensureAdmin(ctx context.Context, q Queries, tenantID string, admin engine.Subject, actor datastore.Actor) (bool, uint64, error) {
	if err := checkSubject(admin); err != nil {
		return false, 0, err
	}
	rev, err := lockTenant(ctx, q, tenantID)
	if err != nil {
		return false, 0, err
	}
	if has, err := q.HasAdmin(ctx, tenantID); err != nil || has {
		return false, policy.Revision(rev), err
	}
	tx := &tenantTx{readTx: readTx{q: q, tenant: tenantID}, actor: actor}
	s := datastore.Subject{SubjectRecord: engine.SubjectRecord{Subject: admin, Active: true}, Source: datastore.SubjectManual}
	inserted, err := q.InsertSubject(ctx, tenantID, s)
	if err != nil {
		return false, 0, err
	}
	if inserted {
		tx.record("subject.create", nil, subjectAudit(s))
	}
	// An inactive subject may already hold the binding, which then stays.
	b := engine.Binding{RoleID: engine.AdminRoleID, MemberType: engine.MemberType(admin.Type), MemberID: admin.ID}
	_, found, err := q.FindBinding(ctx, tenantID, b)
	if err != nil {
		return false, 0, err
	}
	if !found {
		if err := tx.bind(ctx, b.RoleID, b.MemberType, b.MemberID); err != nil {
			return false, 0, err
		}
	}
	has, err := q.HasAdmin(ctx, tenantID)
	if err != nil {
		return false, 0, err
	}
	if !has {
		return false, 0, fmt.Errorf("%w: binding %v would leave tenant %s with no Admin, as it is inactive", datastore.ErrInvalid, admin, tenantID)
	}
	bumped, err := finish(ctx, q, tenantScope(q, tenantID), rev, actor, tx.changes)
	if err != nil {
		return false, 0, err
	}
	return true, bumped, nil
}

// lockTenant locks a provisioned tenant's revision row and returns the
// revision. An id that could never be provisioned does not reach the
// database.
func lockTenant(ctx context.Context, q Queries, tenantID string) (int64, error) {
	if !datastore.ValidTenantID(tenantID) {
		return 0, fmt.Errorf("%w: %q", datastore.ErrTenantNotProvisioned, tenantID)
	}
	rev, found, err := q.LockTenant(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, fmt.Errorf("%w: %s", datastore.ErrTenantNotProvisioned, tenantID)
	}
	return rev, nil
}

// finish bumps the revision, writes the audit entries and notifies, when
// anything changed.
func finish(ctx context.Context, q Queries, s scope, rev int64, actor datastore.Actor, cs []change) (uint64, error) {
	if len(cs) == 0 {
		return policy.Revision(rev), nil
	}
	rev, err := s.bump(ctx)
	if err != nil {
		return 0, err
	}
	entries := make([]Audit, len(cs))
	for i, c := range cs {
		a := Audit{TenantID: s.tenant, Revision: rev, Actor: actor.ID, Impersonator: actor.Impersonator, Operation: c.op}
		if a.Before, err = marshal(c.before); err != nil {
			return 0, err
		}
		if a.After, err = marshal(c.after); err != nil {
			return 0, err
		}
		entries[i] = a
	}
	if err := q.InsertAudits(ctx, entries); err != nil {
		return 0, err
	}
	if err := q.Notify(ctx, fmt.Sprintf("%s:%d", s.channel, rev)); err != nil {
		return 0, err
	}
	return policy.Revision(rev), nil
}

func marshal(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("audit entry: %w", err)
	}
	return b, nil
}

// canonicalID returns a group or binding id in the form the store keys by,
// or ErrNotFound when it is not a UUID, since no such row can exist.
func canonicalID(what, id string) (string, error) {
	u, err := uuid.Parse(id)
	if err != nil {
		return "", fmt.Errorf("%w: %s %q", datastore.ErrNotFound, what, id)
	}
	return u.String(), nil
}
