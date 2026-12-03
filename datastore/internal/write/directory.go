package write

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/google/uuid"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// maxAuditSubjects caps the subjects one group.members entry holds, so no
// audit row grows without bound.
const maxAuditSubjects = 1000

var _ datastore.DirectoryWriter = Writer{}

// WriteDirectory runs fn as one directory sync write, as
// datastore.DirectoryWriter says. The changes fn makes are written once it
// returns, in a few set statements.
func (w Writer) WriteDirectory(ctx context.Context, tenantID string, actor datastore.Actor, fn func(datastore.DirectoryTx) error) (uint64, error) {
	return w.revision(ctx, func(q Queries) (uint64, error) {
		rev, err := lockTenant(ctx, q, tenantID)
		if err != nil {
			return 0, err
		}
		tx := newDirectoryTx(q, tenantID)
		if err := fn(tx); err != nil {
			return 0, err
		}
		if tx.err != nil {
			return 0, tx.err
		}
		if err := tx.flush(ctx); err != nil {
			return 0, err
		}
		return finish(ctx, q, tenantScope(q, tenantID), rev, actor, tx.changes)
	})
}

// directoryTx is a read-through, write-behind working set. A change reads
// its state from the caches, loading on a miss, changes it in memory and
// marks it dirty. flush writes what is dirty. Every map lives for one
// transaction and holds at most what its changes name, so a request's
// limits bound it.
type directoryTx struct {
	q      Queries
	tenant string
	txState

	subjects map[engine.Subject]*subjectEntry
	groups   map[string]*groupEntry                     // by external id
	members  map[string]map[engine.Subject]*memberEntry // by group id
	// created and cleared are the groups with no stored members as of the
	// next flush, so their memberships are absent without a read. flush
	// deletes the members of those cleared.
	created, cleared map[string]bool
}

// subjectEntry is a subject as this write leaves it. found is false for
// one that does not exist.
type subjectEntry struct {
	DirectorySubject
	found, dirty bool
}

// groupEntry is a directory group as this write leaves it. found is false
// for one that does not exist.
type groupEntry struct {
	DirectoryGroup
	found, dirty bool
}

// memberEntry is a membership as stored, once any clear of its group is
// flushed, and as this write leaves it.
type memberEntry struct{ stored, now bool }

func newDirectoryTx(q Queries, tenant string) *directoryTx {
	return &directoryTx{
		q: q, tenant: tenant,
		subjects: map[engine.Subject]*subjectEntry{},
		groups:   map[string]*groupEntry{},
		members:  map[string]map[engine.Subject]*memberEntry{},
		created:  map[string]bool{},
		cleared:  map[string]bool{},
	}
}

var _ datastore.DirectoryTx = (*directoryTx)(nil)

const (
	unchanged = datastore.DirectoryUnchanged
	applied   = datastore.DirectoryApplied
	stale     = datastore.DirectoryStale
)

func checkVersion(version int64) error {
	if version < 1 {
		return fmt.Errorf("%w: source version %d is below 1", datastore.ErrInvalid, version)
	}
	return nil
}

// checkDirectoryUser accepts a user with an id, the only subjects the
// directory writes.
func checkDirectoryUser(s engine.Subject, version int64) error {
	if s.Type != engine.User || s.ID == "" {
		return fmt.Errorf("%w: directory subjects are users, got %v", datastore.ErrInvalid, s)
	}
	return checkVersion(version)
}

func checkExternalID(externalID string, version int64) error {
	if externalID == "" {
		return fmt.Errorf("%w: a directory group needs an external id", datastore.ErrInvalid)
	}
	return checkVersion(version)
}

func (t *directoryTx) Load(ctx context.Context, refs datastore.DirectoryRefs) (err error) {
	defer func() { t.track(err) }()
	subjects, groups := slices.Clone(refs.Subjects), slices.Clone(refs.Groups)
	for _, m := range refs.Members {
		subjects = append(subjects, m.Subject)
		groups = append(groups, m.Group)
	}
	if err := t.loadSubjects(ctx, subjects); err != nil {
		return err
	}
	if err := t.loadGroups(ctx, groups); err != nil {
		return err
	}
	var members []Membership
	for _, m := range refs.Members {
		if g := t.groups[m.Group]; g.found {
			members = append(members, Membership{GroupID: g.ID, Subject: m.Subject})
		}
	}
	return t.loadMembers(ctx, members)
}

// loadSubjects caches those of subjects not cached yet, in one read.
func (t *directoryTx) loadSubjects(ctx context.Context, subjects []engine.Subject) error {
	var missing []engine.Subject
	for _, s := range subjects {
		if _, ok := t.subjects[s]; !ok {
			t.subjects[s] = &subjectEntry{DirectorySubject: DirectorySubject{Subject: datastore.Subject{SubjectRecord: engine.SubjectRecord{Subject: s}}}}
			missing = append(missing, s)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	found, err := t.q.DirectorySubjects(ctx, t.tenant, missing)
	if err != nil {
		return err
	}
	for _, s := range found {
		if e, ok := t.subjects[s.Subject.Subject]; ok {
			e.DirectorySubject, e.found = s, true
		}
	}
	return nil
}

// loadGroups caches those of the groups not cached yet, in one read.
func (t *directoryTx) loadGroups(ctx context.Context, externalIDs []string) error {
	var missing []string
	for _, id := range externalIDs {
		if _, ok := t.groups[id]; !ok {
			t.groups[id] = &groupEntry{}
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	found, err := t.q.DirectoryGroups(ctx, t.tenant, missing)
	if err != nil {
		return err
	}
	for _, g := range found {
		if e, ok := t.groups[g.ExternalID]; ok {
			g.KeepDeletedAt = g.Deleted
			e.DirectoryGroup, e.found = g, true
		}
	}
	return nil
}

// loadMembers caches those of members not cached yet, reading only those
// of groups that may have stored members.
func (t *directoryTx) loadMembers(ctx context.Context, members []Membership) error {
	var missing []Membership
	for _, m := range members {
		group := t.members[m.GroupID]
		if group == nil {
			group = map[engine.Subject]*memberEntry{}
			t.members[m.GroupID] = group
		}
		if _, ok := group[m.Subject]; ok {
			continue
		}
		group[m.Subject] = &memberEntry{}
		if !t.created[m.GroupID] && !t.cleared[m.GroupID] {
			missing = append(missing, m)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	found, err := t.q.Memberships(ctx, t.tenant, missing)
	if err != nil {
		return err
	}
	for _, m := range found {
		if e, ok := t.members[m.GroupID][m.Subject]; ok {
			e.stored, e.now = true, true
		}
	}
	return nil
}

func (t *directoryTx) subject(ctx context.Context, s engine.Subject) (*subjectEntry, error) {
	if err := t.loadSubjects(ctx, []engine.Subject{s}); err != nil {
		return nil, err
	}
	return t.subjects[s], nil
}

func (t *directoryTx) group(ctx context.Context, externalID string) (*groupEntry, error) {
	if err := t.loadGroups(ctx, []string{externalID}); err != nil {
		return nil, err
	}
	return t.groups[externalID], nil
}

func (t *directoryTx) member(ctx context.Context, groupID string, s engine.Subject) (*memberEntry, error) {
	if err := t.loadMembers(ctx, []Membership{{GroupID: groupID, Subject: s}}); err != nil {
		return nil, err
	}
	return t.members[groupID][s], nil
}

// flush writes every dirty entry, each key once, in an order the foreign
// keys allow: users, groups, the members of groups deleted since the last
// flush, removals and then additions. Each step is one set call, skipped
// when it has nothing to write.
func (t *directoryTx) flush(ctx context.Context) error {
	var (
		subjects       []DirectorySubject
		groups         []DirectoryGroup
		remove, insert []Membership
	)
	for _, e := range t.subjects {
		if e.dirty {
			subjects = append(subjects, e.DirectorySubject)
		}
	}
	for _, e := range t.groups {
		if e.dirty {
			groups = append(groups, e.DirectoryGroup)
		}
	}
	for groupID, group := range t.members {
		for s, e := range group {
			switch {
			case e.stored && !e.now:
				remove = append(remove, Membership{GroupID: groupID, Subject: s})
			case !e.stored && e.now:
				insert = append(insert, Membership{GroupID: groupID, Subject: s})
			}
		}
	}
	if len(subjects) > 0 {
		if err := t.q.PutDirectorySubjects(ctx, t.tenant, subjects); err != nil {
			return err
		}
	}
	if len(groups) > 0 {
		if err := t.q.PutDirectoryGroups(ctx, t.tenant, groups); err != nil {
			return err
		}
	}
	if len(t.cleared) > 0 {
		if err := t.q.ClearGroupMembers(ctx, t.tenant, slices.Collect(maps.Keys(t.cleared))); err != nil {
			return err
		}
	}
	if len(remove) > 0 {
		if err := t.q.RemoveMembers(ctx, t.tenant, remove); err != nil {
			return err
		}
	}
	if len(insert) > 0 {
		if err := t.q.AddMembers(ctx, t.tenant, insert); err != nil {
			return err
		}
	}
	for _, e := range t.subjects {
		e.dirty = false
	}
	for _, e := range t.groups {
		e.dirty, e.KeepDeletedAt = false, e.Deleted
	}
	for _, group := range t.members {
		for _, e := range group {
			e.stored = e.now
		}
	}
	clear(t.created)
	clear(t.cleared)
	return nil
}

func (t *directoryTx) UpsertSubject(ctx context.Context, spec datastore.SubjectSpec, active bool, version int64) (_ datastore.DirectoryOutcome, err error) {
	defer func() { t.track(err) }()
	if err := checkDirectoryUser(spec.Subject, version); err != nil {
		return unchanged, err
	}
	e, err := t.subject(ctx, spec.Subject)
	if err != nil {
		return unchanged, err
	}
	if version < e.Version {
		return stale, nil
	}
	return t.putSubject(e, datastore.Subject{
		SubjectRecord: engine.SubjectRecord{Subject: spec.Subject, Active: active},
		Source:        datastore.SubjectDirectory,
		DisplayName:   spec.DisplayName,
		Email:         spec.Email,
	}, version), nil
}

func (t *directoryTx) DeactivateSubject(ctx context.Context, s engine.Subject, version int64) (_ datastore.DirectoryOutcome, err error) {
	defer func() { t.track(err) }()
	if err := checkDirectoryUser(s, version); err != nil {
		return unchanged, err
	}
	e, err := t.subject(ctx, s)
	if err != nil {
		return unchanged, err
	}
	if version < e.Version {
		return stale, nil
	}
	after := e.Subject
	after.Active = false
	after.Source = datastore.SubjectDirectory
	return t.putSubject(e, after, version), nil
}

// putSubject sets e to after at version and audits it when it differs from
// what e was.
func (t *directoryTx) putSubject(e *subjectEntry, after datastore.Subject, version int64) datastore.DirectoryOutcome {
	before, found := e.Subject, e.found
	e.Subject, e.Version, e.found, e.dirty = after, version, true, true
	switch {
	case !found:
		t.record("subject.create", nil, subjectAudit(after))
	case before != after:
		t.record("subject.update", subjectAudit(before), subjectAudit(after))
	default:
		return unchanged
	}
	return applied
}

func (t *directoryTx) UpsertGroup(ctx context.Context, externalID, name string, version int64) (_ datastore.DirectoryOutcome, err error) {
	defer func() { t.track(err) }()
	if err := checkExternalID(externalID, version); err != nil {
		return unchanged, err
	}
	if name == "" {
		return unchanged, fmt.Errorf("%w: directory group %s needs a name", datastore.ErrInvalid, externalID)
	}
	e, err := t.group(ctx, externalID)
	if err != nil {
		return unchanged, err
	}
	if version < e.Version {
		return stale, nil
	}
	if !e.found {
		e.DirectoryGroup = DirectoryGroup{
			Group:   datastore.Group{Group: engine.Group{ID: uuid.NewString(), Name: name}, Source: datastore.GroupDirectory, ExternalID: externalID},
			Version: version,
		}
		e.found, e.dirty = true, true
		t.created[e.ID] = true
		t.record("group.create", nil, groupAudit(e.Group))
		return applied, nil
	}
	// A group stored deleted at this version was deleted by this same call,
	// so this is a resend and must not undo it.
	if e.Deleted && e.KeepDeletedAt && version == e.Version {
		return unchanged, nil
	}
	before := e.DirectoryGroup
	e.Name, e.Version, e.Deleted, e.KeepDeletedAt, e.dirty = name, version, false, false, true
	switch {
	case before.Deleted:
		t.record("group.restore", groupAudit(before.Group), groupAudit(e.Group))
	case before.Name != name:
		t.record("group.rename", groupAudit(before.Group), groupAudit(e.Group))
	default:
		return unchanged, nil
	}
	return applied, nil
}

func (t *directoryTx) DeleteGroup(ctx context.Context, externalID string, version int64) (_ datastore.DirectoryOutcome, err error) {
	defer func() { t.track(err) }()
	if err := checkExternalID(externalID, version); err != nil {
		return unchanged, err
	}
	e, err := t.group(ctx, externalID)
	if err != nil {
		return unchanged, err
	}
	if version < e.Version {
		return stale, nil
	}
	if !e.found {
		return unchanged, nil
	}
	wasDeleted := e.Deleted
	e.Version, e.Deleted, e.dirty = version, true, true
	// Every membership of the group is now absent, loaded or not.
	t.cleared[e.ID] = true
	for _, m := range t.members[e.ID] {
		m.stored, m.now = false, false
	}
	if wasDeleted {
		return unchanged, nil
	}
	t.record("group.delete", groupAudit(e.Group), nil)
	return applied, nil
}

func (t *directoryTx) AddMember(ctx context.Context, groupExternalID string, s engine.Subject, version int64) (_ datastore.DirectoryOutcome, err error) {
	defer func() { t.track(err) }()
	if err := checkMemberArgs(groupExternalID, []engine.Subject{s}, version); err != nil {
		return unchanged, err
	}
	g, outcome, err := t.liveGroup(ctx, groupExternalID, version)
	if err != nil || g == nil {
		return outcome, err
	}
	subject, err := t.subject(ctx, s)
	if err != nil {
		return unchanged, err
	}
	if !subject.found {
		return unchanged, fmt.Errorf("%w: subject %v", datastore.ErrNotFound, s)
	}
	g.Version, g.dirty = version, true
	m, err := t.member(ctx, g.ID, s)
	if err != nil || m.now {
		return unchanged, err
	}
	m.now = true
	t.record("group.members", nil, membersPayload{GroupID: g.ID, Added: refs([]engine.Subject{s})})
	return applied, nil
}

func (t *directoryTx) RemoveMember(ctx context.Context, groupExternalID string, s engine.Subject, version int64) (_ datastore.DirectoryOutcome, err error) {
	defer func() { t.track(err) }()
	if err := checkMemberArgs(groupExternalID, []engine.Subject{s}, version); err != nil {
		return unchanged, err
	}
	g, err := t.group(ctx, groupExternalID)
	if err != nil {
		return unchanged, err
	}
	if version < g.Version {
		return stale, nil
	}
	if !g.found {
		return unchanged, nil
	}
	g.Version, g.dirty = version, true
	m, err := t.member(ctx, g.ID, s)
	if err != nil || !m.now {
		return unchanged, err
	}
	m.now = false
	t.record("group.members", nil, membersPayload{GroupID: g.ID, Removed: refs([]engine.Subject{s})})
	return applied, nil
}

// ReplaceMembers reads the group's whole membership, so it writes straight
// to the database: it flushes what is pending first, and drops the group's
// cached memberships after.
func (t *directoryTx) ReplaceMembers(ctx context.Context, groupExternalID string, subjects []engine.Subject, version int64) (added, removed int, isStale bool, err error) {
	defer func() { t.track(err) }()
	if err := checkMemberArgs(groupExternalID, subjects, version); err != nil {
		return 0, 0, false, err
	}
	g, outcome, err := t.liveGroup(ctx, groupExternalID, version)
	if err != nil || g == nil {
		return 0, 0, outcome == stale, err
	}
	want := make(map[engine.Subject]bool, len(subjects))
	var add []engine.Subject
	for _, s := range subjects {
		if !want[s] {
			want[s] = true
			add = append(add, s)
		}
	}
	if err := t.loadSubjects(ctx, add); err != nil {
		return 0, 0, false, err
	}
	for _, s := range add {
		if !t.subjects[s].found {
			return 0, 0, false, fmt.Errorf("%w: subject %v", datastore.ErrNotFound, s)
		}
	}
	if err := t.flush(ctx); err != nil {
		return 0, 0, false, err
	}
	current, err := t.q.GroupMembers(ctx, t.tenant, g.ID)
	if err != nil {
		return 0, 0, false, err
	}
	var remove []engine.Subject
	for _, s := range current {
		if want[s] {
			delete(want, s)
		} else {
			remove = append(remove, s)
		}
	}
	add = slices.DeleteFunc(add, func(s engine.Subject) bool { return !want[s] })
	if len(add) > 0 {
		if err := t.q.AddMembers(ctx, t.tenant, memberships(g.ID, add)); err != nil {
			return 0, 0, false, err
		}
	}
	if len(remove) > 0 {
		if err := t.q.RemoveMembers(ctx, t.tenant, memberships(g.ID, remove)); err != nil {
			return 0, 0, false, err
		}
	}
	delete(t.members, g.ID)
	g.Version, g.dirty = version, true
	t.recordMembers(g.ID, add, remove)
	return len(add), len(remove), false, nil
}

func memberships(groupID string, subjects []engine.Subject) []Membership {
	out := make([]Membership, len(subjects))
	for i, s := range subjects {
		out[i] = Membership{GroupID: groupID, Subject: s}
	}
	return out
}

// recordMembers audits a membership diff in entries of at most
// maxAuditSubjects subjects.
func (t *directoryTx) recordMembers(groupID string, added, removed []engine.Subject) {
	for chunk := range slices.Chunk(added, maxAuditSubjects) {
		t.record("group.members", nil, membersPayload{GroupID: groupID, Added: refs(chunk)})
	}
	for chunk := range slices.Chunk(removed, maxAuditSubjects) {
		t.record("group.members", nil, membersPayload{GroupID: groupID, Removed: refs(chunk)})
	}
}

// liveGroup finds a group to add members to. With no group to write, it
// returns none and the outcome: stale for a change older than the group's
// version, and unchanged for a group deleted at this very version, which is
// a call that adds and then deletes being sent again. An unknown group, or
// one deleted earlier, is ErrNotFound.
func (t *directoryTx) liveGroup(ctx context.Context, externalID string, version int64) (*groupEntry, datastore.DirectoryOutcome, error) {
	g, err := t.group(ctx, externalID)
	switch {
	case err != nil:
		return nil, unchanged, err
	case version < g.Version:
		return nil, stale, nil
	case g.found && g.Deleted && version == g.Version:
		return nil, unchanged, nil
	case !g.found || g.Deleted:
		return nil, unchanged, fmt.Errorf("%w: directory group %s", datastore.ErrNotFound, externalID)
	}
	return g, unchanged, nil
}

// checkMemberArgs accepts a group's external id, members that are users or
// services with ids, and a version.
func checkMemberArgs(externalID string, subjects []engine.Subject, version int64) error {
	for _, s := range subjects {
		if err := checkSubject(s); err != nil {
			return err
		}
	}
	return checkExternalID(externalID, version)
}
