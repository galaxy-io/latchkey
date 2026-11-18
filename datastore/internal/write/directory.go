package write

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// directoryTx is a directory sync write to one tenant. Every method checks
// the stored version first, so a stale change is skipped before anything
// else about it is looked at.
type directoryTx struct {
	q      Queries
	tenant string
	txState
}

var _ datastore.DirectoryTx = (*directoryTx)(nil)

// Subjects

func (t *directoryTx) UpsertSubject(ctx context.Context, spec datastore.SubjectSpec, active bool, version int64) (_ bool, err error) {
	defer func() { t.track(err) }()
	if err := checkSubject(spec.Subject); err != nil {
		return false, err
	}
	return t.saveSubject(ctx, spec.Subject, version, func(r *engine.SubjectRecord) {
		r.Active, r.DisplayName, r.Email = active, spec.DisplayName, spec.Email
	})
}

func (t *directoryTx) DeactivateSubject(ctx context.Context, s engine.Subject, version int64) (_ bool, err error) {
	defer func() { t.track(err) }()
	if err := checkSubject(s); err != nil {
		return false, err
	}
	return t.saveSubject(ctx, s, version, func(r *engine.SubjectRecord) { r.Active = false })
}

// saveSubject applies set to the stored subject, or to a new one, and saves
// it as a directory subject at version.
func (t *directoryTx) saveSubject(ctx context.Context, s engine.Subject, version int64, set func(*engine.SubjectRecord)) (bool, error) {
	before, found, err := t.q.GetDirectorySubject(ctx, t.tenant, s)
	if err != nil {
		return false, err
	}
	if found && before.Version.skips(version) {
		return false, nil
	}
	after := DirectorySubject{Version: Version{Value: version, Set: true}}
	if found {
		after.SubjectRecord = before.SubjectRecord
	} else {
		after.Subject.Subject = s
	}
	after.Source = engine.SubjectDirectory
	set(&after.SubjectRecord)
	changed := !found || after.SubjectRecord != before.SubjectRecord
	if !changed && before.Version == after.Version {
		return false, nil
	}
	if err := t.q.SaveDirectorySubject(ctx, t.tenant, after); err != nil {
		return false, err
	}
	switch {
	case !found:
		t.record("subject.create", nil, subjectAudit(after.Subject))
	case changed:
		t.record("subject.update", subjectAudit(before.Subject), subjectAudit(after.Subject))
	}
	return changed, nil
}

// Groups

func (t *directoryTx) UpsertGroup(ctx context.Context, externalID, name string, version int64) (_ bool, err error) {
	defer func() { t.track(err) }()
	if externalID == "" {
		return false, fmt.Errorf("%w: a directory group needs an external id", datastore.ErrInvalid)
	}
	if err := checkName("group", name); err != nil {
		return false, err
	}
	before, found, err := t.q.GetDirectoryGroup(ctx, t.tenant, externalID)
	if err != nil {
		return false, err
	}
	if found && before.Source != engine.GroupDirectory {
		return false, fmt.Errorf("%w: group %q is %s", datastore.ErrReadOnly, before.Name, before.Source)
	}
	if found && before.Version.skips(version) {
		return false, nil
	}
	if !found || before.Name != name {
		if err := t.checkDirectoryName(ctx, name); err != nil {
			return false, err
		}
	}
	after := DirectoryGroup{Version: Version{Value: version, Set: true}}
	if !found {
		after.Group = datastore.Group{Group: engine.Group{ID: uuid.NewString(), Name: name, Source: engine.GroupDirectory, ExternalID: externalID}}
		if err := t.q.InsertDirectoryGroup(ctx, t.tenant, after); err != nil {
			return false, err
		}
		t.record("group.create", nil, groupAudit(after.Group))
		return true, nil
	}
	after.Group = before.Group
	after.Name = name
	if after == before {
		return false, nil
	}
	if err := t.q.UpdateDirectoryGroup(ctx, t.tenant, after); err != nil {
		return false, err
	}
	switch {
	case before.Deleted:
		t.record("group.restore", nil, groupAudit(after.Group))
	case before.Name != name:
		t.record("group.rename", groupAudit(before.Group), groupAudit(after.Group))
	default:
		return false, nil // only the version moved
	}
	return true, nil
}

func (t *directoryTx) DeleteGroup(ctx context.Context, externalID string, version int64) (_ bool, err error) {
	defer func() { t.track(err) }()
	before, found, err := t.directoryGroup(ctx, externalID)
	if err != nil || !found || before.Version.skips(version) {
		return false, err
	}
	after := before
	after.Deleted, after.Version = true, Version{Value: version, Set: true}
	if after == before {
		return false, nil
	}
	if err := t.q.UpdateDirectoryGroup(ctx, t.tenant, after); err != nil {
		return false, err
	}
	if before.Deleted {
		return false, nil // only the version moved
	}
	// A recreated group starts with no members until the directory adds
	// them, so it never regains someone removed while it was gone.
	if err := t.q.ClearMembers(ctx, t.tenant, before.ID); err != nil {
		return false, err
	}
	t.record("group.delete", groupAudit(before.Group), nil)
	return true, nil
}

func (t *directoryTx) AddMember(ctx context.Context, groupExternalID string, s engine.Subject, version int64) (_ bool, err error) {
	defer func() { t.track(err) }()
	added, _, err := t.changeMembers(ctx, groupExternalID, version, true, func(g DirectoryGroup) ([]engine.Subject, []engine.Subject, error) {
		if err := t.mustExist(ctx, s); err != nil {
			return nil, nil, err
		}
		ok, err := t.q.AddMember(ctx, t.tenant, g.ID, s)
		if !ok || err != nil {
			return nil, nil, err
		}
		return []engine.Subject{s}, nil, nil
	})
	return added > 0, err
}

func (t *directoryTx) RemoveMember(ctx context.Context, groupExternalID string, s engine.Subject, version int64) (_ bool, err error) {
	defer func() { t.track(err) }()
	_, removed, err := t.changeMembers(ctx, groupExternalID, version, false, func(g DirectoryGroup) ([]engine.Subject, []engine.Subject, error) {
		ok, err := t.q.RemoveMember(ctx, t.tenant, g.ID, s)
		if !ok || err != nil {
			return nil, nil, err
		}
		return nil, []engine.Subject{s}, nil
	})
	return removed > 0, err
}

func (t *directoryTx) ReplaceMembers(ctx context.Context, groupExternalID string, subjects []engine.Subject, version int64) (_, _ int, err error) {
	defer func() { t.track(err) }()
	return t.changeMembers(ctx, groupExternalID, version, true, func(g DirectoryGroup) ([]engine.Subject, []engine.Subject, error) {
		want := map[engine.Subject]bool{}
		for _, s := range subjects {
			if err := t.mustExist(ctx, s); err != nil {
				return nil, nil, err
			}
			want[s] = true
		}
		current, err := t.q.ListMembers(ctx, t.tenant, g.ID)
		if err != nil {
			return nil, nil, err
		}
		var added, removed []engine.Subject
		for _, s := range current {
			if want[s] {
				delete(want, s)
				continue
			}
			if _, err := t.q.RemoveMember(ctx, t.tenant, g.ID, s); err != nil {
				return nil, nil, err
			}
			removed = append(removed, s)
		}
		for _, s := range sortedSubjects(want) {
			if _, err := t.q.AddMember(ctx, t.tenant, g.ID, s); err != nil {
				return nil, nil, err
			}
			added = append(added, s)
		}
		return added, removed, nil
	})
}

// changeMembers runs change on a live directory group, unless version is
// stale, then stores version and audits the membership diff change reports.
// A missing or deleted group is ErrNotFound when the change needs it, and
// otherwise changes nothing.
func (t *directoryTx) changeMembers(ctx context.Context, externalID string, version int64, needGroup bool,
	change func(DirectoryGroup) (added, removed []engine.Subject, err error),
) (int, int, error) {
	g, found, err := t.directoryGroup(ctx, externalID)
	if err != nil {
		return 0, 0, err
	}
	if found && g.Version.skips(version) {
		return 0, 0, nil
	}
	if !found || g.Deleted {
		if needGroup {
			return 0, 0, fmt.Errorf("%w: directory group %q", datastore.ErrNotFound, externalID)
		}
		return 0, 0, nil
	}
	added, removed, err := change(g)
	if err != nil {
		return 0, 0, err
	}
	if v := (Version{Value: version, Set: true}); v != g.Version {
		g.Version = v
		if err := t.q.UpdateDirectoryGroup(ctx, t.tenant, g); err != nil {
			return 0, 0, err
		}
	}
	if len(added) > 0 || len(removed) > 0 {
		t.record("group.members", nil, membersPayload{GroupID: g.ID, Added: refs(added), Removed: refs(removed)})
	}
	return len(added), len(removed), nil
}

// directoryGroup finds a group directory sync owns, deleted or not. A group
// with the external id from another source is read only to it.
func (t *directoryTx) directoryGroup(ctx context.Context, externalID string) (DirectoryGroup, bool, error) {
	if externalID == "" {
		return DirectoryGroup{}, false, fmt.Errorf("%w: a directory group needs an external id", datastore.ErrInvalid)
	}
	g, found, err := t.q.GetDirectoryGroup(ctx, t.tenant, externalID)
	if err != nil || !found {
		return DirectoryGroup{}, false, err
	}
	if g.Source != engine.GroupDirectory {
		return DirectoryGroup{}, false, fmt.Errorf("%w: group %q is %s", datastore.ErrReadOnly, g.Name, g.Source)
	}
	return g, true, nil
}

func (t *directoryTx) mustExist(ctx context.Context, s engine.Subject) error {
	if err := checkSubject(s); err != nil {
		return err
	}
	_, found, err := t.q.GetSubject(ctx, t.tenant, s)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: subject %v", datastore.ErrNotFound, s)
	}
	return nil
}

// checkDirectoryName refuses a name another directory group holds, deleted
// or not, and Everyone.
func (t *directoryTx) checkDirectoryName(ctx context.Context, name string) error {
	if strings.EqualFold(name, AllMembers) {
		return fmt.Errorf("%w: %q is built in", datastore.ErrConflict, AllMembers)
	}
	taken, err := t.q.DirectoryGroupNamed(ctx, t.tenant, name)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("%w: directory group %q", datastore.ErrConflict, name)
	}
	return nil
}

// sortedSubjects returns a set's subjects by type, then id, so a diff is
// applied and audited in the same order every time.
func sortedSubjects(set map[engine.Subject]bool) []engine.Subject {
	out := make([]engine.Subject, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b engine.Subject) int {
		if c := strings.Compare(string(a.Type), string(b.Type)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
