package write

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Everyone is the built-in group every tenant has.
const Everyone = "Everyone"

type tenantTx struct {
	readTx
	actor datastore.Actor
	txState
}

var _ datastore.TenantTx = (*tenantTx)(nil)

// provision creates a new tenant's Everyone group, its Viewer binding,
// and the first Admin, each audited as its own change.
func (t *tenantTx) provision(ctx context.Context, firstAdmin *engine.Subject) error {
	all := datastore.Group{
		Group:  engine.Group{ID: uuid.NewString(), Name: Everyone, Builtin: true},
		Source: datastore.GroupBuiltin,
	}
	if err := t.q.InsertGroup(ctx, t.tenant, all); err != nil {
		return err
	}
	t.record("group.create", nil, groupAudit(all))
	if err := t.bind(ctx, engine.ViewerRoleID, engine.MemberGroup, all.ID); err != nil {
		return err
	}
	if firstAdmin == nil {
		return nil
	}
	admin := datastore.Subject{
		SubjectRecord: engine.SubjectRecord{Subject: *firstAdmin, Active: true},
		Source:        datastore.SubjectManual,
	}
	if _, err := t.q.InsertSubject(ctx, t.tenant, admin); err != nil {
		return err
	}
	t.record("subject.create", nil, subjectAudit(admin))
	return t.bind(ctx, engine.AdminRoleID, engine.MemberType(firstAdmin.Type), firstAdmin.ID)
}

// startGroups creates a new tenant's directory groups and binds each to its
// role. They are written as the oldest change the directory can send, so
// every real one applies.
func (t *tenantTx) startGroups(ctx context.Context, groups []datastore.StartingGroup) error {
	dir := newDirectoryTx(t.q, t.tenant)
	for _, g := range groups {
		if _, err := dir.UpsertGroup(ctx, g.ExternalID, g.ExternalID, 1); err != nil {
			return err
		}
	}
	if err := dir.flush(ctx); err != nil {
		return err
	}
	t.changes = append(t.changes, dir.changes...)
	for _, g := range groups {
		if _, err := t.CreateBinding(ctx, datastore.BindingSpec{Role: g.Role, MemberType: engine.MemberGroup, MemberID: dir.groups[g.ExternalID].ID}); err != nil {
			return err
		}
	}
	return nil
}

func (t *tenantTx) bind(ctx context.Context, roleID string, memberType engine.MemberType, memberID string) error {
	b, err := t.q.InsertBinding(ctx, t.tenant, engine.Binding{
		ID: uuid.NewString(), RoleID: roleID, MemberType: memberType, MemberID: memberID,
	}, t.actor.ID)
	if err != nil {
		return err
	}
	t.record("binding.create", nil, bindingAudit(b.Binding))
	return nil
}

// Roles

func (t *tenantTx) CreateRole(ctx context.Context, r datastore.RoleSpec) (_ datastore.Role, err error) {
	defer func() { t.track(err) }()
	if err := checkName("role", r.Name); err != nil {
		return datastore.Role{}, err
	}
	if builtinRoleName(r.Name) {
		return datastore.Role{}, fmt.Errorf("%w: role %q is built in", datastore.ErrConflict, r.Name)
	}
	_, found, err := t.q.GetRole(ctx, t.tenant, r.Name)
	if err != nil {
		return datastore.Role{}, err
	}
	if found {
		return datastore.Role{}, fmt.Errorf("%w: role %q", datastore.ErrConflict, r.Name)
	}
	perms, err := t.checkPermissions(ctx, r.Permissions)
	if err != nil {
		return datastore.Role{}, err
	}
	role := datastore.Role{
		Role:        engine.Role{ID: uuid.NewString(), Name: r.Name, Permissions: perms},
		Description: r.Description,
	}
	if err := t.q.InsertRole(ctx, t.tenant, role, t.actor.ID); err != nil {
		return datastore.Role{}, err
	}
	t.record("role.create", nil, roleAudit(role))
	return role, nil
}

func (t *tenantTx) UpdateRole(ctx context.Context, name string, r datastore.RoleSpec, etag string) (_ datastore.Role, err error) {
	defer func() { t.track(err) }()
	before, err := t.customRole(ctx, name)
	if err != nil {
		return datastore.Role{}, err
	}
	if etag == "" {
		return datastore.Role{}, fmt.Errorf("%w: an update needs the etag of role %q as it was read", datastore.ErrInvalid, name)
	}
	if before.ETag() != etag {
		return datastore.Role{}, fmt.Errorf("%w: role %q has changed since it was read", datastore.ErrStale, name)
	}
	perms, err := t.checkPermissions(ctx, r.Permissions)
	if err != nil {
		return datastore.Role{}, err
	}
	before.Permissions = normalize(before.Permissions)
	after := before
	after.Description = r.Description
	after.Permissions = perms
	if after.Description == before.Description && slices.Equal(after.Permissions, before.Permissions) {
		return before, nil
	}
	if err := t.q.ReplaceRole(ctx, t.tenant, after); err != nil {
		return datastore.Role{}, err
	}
	t.record("role.update", roleAudit(before), roleAudit(after))
	return after, nil
}

func (t *tenantTx) DeleteRole(ctx context.Context, name string) (err error) {
	defer func() { t.track(err) }()
	role, err := t.customRole(ctx, name)
	if err != nil {
		return err
	}
	inUse, err := t.q.RoleHasBindings(ctx, t.tenant, role.ID)
	if err != nil {
		return err
	}
	if inUse {
		return fmt.Errorf("%w: role %q has bindings", datastore.ErrInUse, name)
	}
	if err := t.q.DeleteRole(ctx, t.tenant, role.ID); err != nil {
		return err
	}
	t.record("role.delete", roleAudit(role), nil)
	return nil
}

// customRole finds one of the tenant's custom roles by name.
func (t *tenantTx) customRole(ctx context.Context, name string) (datastore.Role, error) {
	role, found, err := t.q.GetRole(ctx, t.tenant, name)
	if err != nil {
		return datastore.Role{}, err
	}
	if !found {
		return datastore.Role{}, fmt.Errorf("%w: role %q", datastore.ErrNotFound, name)
	}
	if role.Builtin() {
		return datastore.Role{}, fmt.Errorf("%w: role %q is built in", datastore.ErrReadOnly, name)
	}
	return role, nil
}

func builtinRoleName(name string) bool {
	for _, r := range engine.BuiltinRoles {
		if strings.EqualFold(r.Name, name) {
			return true
		}
	}
	return false
}

// checkPermissions validates permissions against the registered kinds and
// returns them sorted without duplicates. A wildcard needs a known domain;
// an exact kind must be live, support the action, and not be admin only.
func (t *tenantTx) checkPermissions(ctx context.Context, perms []engine.Permission) ([]engine.Permission, error) {
	for _, p := range perms {
		if !p.Action.Valid() {
			return nil, fmt.Errorf("%w: action %q", datastore.ErrInvalid, p.Action)
		}
		if domain, ok := strings.CutSuffix(p.KindPattern, ".*"); ok {
			_, found, err := t.q.GetDomain(ctx, domain)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, fmt.Errorf("%w: domain %q", datastore.ErrInvalid, domain)
			}
			continue
		}
		k, found, err := t.q.GetKind(ctx, p.KindPattern)
		if err != nil {
			return nil, err
		}
		if !found || k.Retired || k.AdminOnly || !k.Supports(p.Action) {
			return nil, fmt.Errorf("%w: %s on %q", datastore.ErrInvalid, p.Action, p.KindPattern)
		}
	}
	return normalize(perms), nil
}

func normalize(perms []engine.Permission) []engine.Permission {
	out := slices.Clone(perms)
	slices.SortFunc(out, func(a, b engine.Permission) int {
		return cmp.Or(cmp.Compare(a.KindPattern, b.KindPattern), cmp.Compare(a.Action, b.Action))
	})
	return slices.Compact(out)
}

// Bindings

func (t *tenantTx) CreateBinding(ctx context.Context, spec datastore.BindingSpec) (_ datastore.Binding, err error) {
	defer func() { t.track(err) }()
	role, found, err := t.q.GetRole(ctx, t.tenant, spec.Role)
	if err != nil {
		return datastore.Binding{}, err
	}
	if !found {
		return datastore.Binding{}, fmt.Errorf("%w: role %q", datastore.ErrNotFound, spec.Role)
	}
	b := engine.Binding{RoleID: role.ID, MemberType: spec.MemberType, Kind: spec.Kind, ResourceID: spec.ResourceID}
	if b.MemberID, err = t.checkMember(ctx, spec.MemberType, spec.MemberID); err != nil {
		return datastore.Binding{}, err
	}
	existing, found, err := t.q.FindBinding(ctx, t.tenant, b)
	if err != nil {
		return datastore.Binding{}, err
	}
	if found {
		existing.Role = role.Name
		return existing, nil
	}
	if err := t.checkScope(ctx, role.Role, b); err != nil {
		return datastore.Binding{}, err
	}
	b.ID = uuid.NewString()
	stored, err := t.q.InsertBinding(ctx, t.tenant, b, t.actor.ID)
	if err != nil {
		return datastore.Binding{}, err
	}
	stored.Role = role.Name
	t.record("binding.create", nil, bindingAudit(stored.Binding))
	return stored, nil
}

// checkMember returns the member's id as stored, or ErrInvalid when the
// tenant has no such subject or group.
func (t *tenantTx) checkMember(ctx context.Context, memberType engine.MemberType, id string) (string, error) {
	invalid := fmt.Errorf("%w: member %s:%s", datastore.ErrInvalid, memberType, id)
	switch memberType {
	case engine.MemberUser, engine.MemberService:
		_, found, err := t.q.GetSubject(ctx, t.tenant, engine.Subject{Type: engine.SubjectType(memberType), ID: id})
		if err != nil {
			return "", err
		}
		if found {
			return id, nil
		}
	case engine.MemberGroup:
		groupID, err := canonicalID("group", id)
		if err != nil {
			return "", invalid
		}
		_, found, err := t.q.GetGroup(ctx, t.tenant, groupID)
		if err != nil {
			return "", err
		}
		if found {
			return groupID, nil
		}
	}
	return "", invalid
}

// checkScope accepts tenant scope, or one resource of a live,
// resource-scoped kind the role can grant something on.
func (t *tenantTx) checkScope(ctx context.Context, role engine.Role, b engine.Binding) error {
	if b.Kind == "" && b.ResourceID == "" {
		return nil
	}
	if b.Kind == "" || b.ResourceID == "" {
		return fmt.Errorf("%w: a resource scope needs both a kind and a resource id", datastore.ErrInvalid)
	}
	k, found, err := t.q.GetKind(ctx, b.Kind)
	if err != nil {
		return err
	}
	if !found || k.Retired || !k.ResourceScoped {
		return fmt.Errorf("%w: kind %q cannot scope a binding", datastore.ErrInvalid, b.Kind)
	}
	if !role.GrantsOnResource(k) {
		return fmt.Errorf("%w: role %q grants nothing on one %s", datastore.ErrInvalid, role.Name, b.Kind)
	}
	return nil
}

func (t *tenantTx) DeleteBinding(ctx context.Context, bindingID string) (err error) {
	defer func() { t.track(err) }()
	id, err := canonicalID("binding", bindingID)
	if err != nil {
		return err
	}
	deleted, found, err := t.q.DeleteBinding(ctx, t.tenant, id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: binding %s", datastore.ErrNotFound, id)
	}
	t.record("binding.delete", bindingAudit(deleted.Binding), nil)
	return nil
}

func (t *tenantTx) PurgeResource(ctx context.Context, owner engine.Subject, kind, resourceID string) (_ int, err error) {
	defer func() { t.track(err) }()
	domain, _, _ := strings.Cut(kind, ".")
	d, found, err := t.q.GetDomain(ctx, domain)
	if err != nil {
		return 0, err
	}
	if !found || d.Owner != owner {
		return 0, fmt.Errorf("%w: %v does not own domain %q", datastore.ErrNotOwner, owner, domain)
	}
	n, err := t.q.PurgeResource(ctx, t.tenant, kind, resourceID)
	if err != nil {
		return 0, err
	}
	if n > 0 {
		t.record("resource.purge", nil, purgePayload{Kind: kind, ResourceID: resourceID})
	}
	return int(n), nil
}

// Groups

func (t *tenantTx) CreateGroup(ctx context.Context, name string) (_ datastore.Group, err error) {
	defer func() { t.track(err) }()
	if err := t.checkGroupName(ctx, name); err != nil {
		return datastore.Group{}, err
	}
	g := datastore.Group{Group: engine.Group{ID: uuid.NewString(), Name: name}, Source: datastore.GroupManual}
	if err := t.q.InsertGroup(ctx, t.tenant, g); err != nil {
		return datastore.Group{}, err
	}
	t.record("group.create", nil, groupAudit(g))
	return g, nil
}

func (t *tenantTx) RenameGroup(ctx context.Context, groupID, name string) (_ datastore.Group, err error) {
	defer func() { t.track(err) }()
	before, err := t.manualGroup(ctx, groupID)
	if err != nil {
		return datastore.Group{}, err
	}
	if before.Name == name {
		return before, nil
	}
	if err := t.checkGroupName(ctx, name); err != nil {
		return datastore.Group{}, err
	}
	if err := t.q.RenameGroup(ctx, t.tenant, before.ID, name); err != nil {
		return datastore.Group{}, err
	}
	after := before
	after.Name = name
	t.record("group.rename", groupAudit(before), groupAudit(after))
	return after, nil
}

func (t *tenantTx) DeleteGroup(ctx context.Context, groupID string) (err error) {
	defer func() { t.track(err) }()
	g, err := t.manualGroup(ctx, groupID)
	if err != nil {
		return err
	}
	inUse, err := t.q.GroupHasBindings(ctx, t.tenant, g.ID)
	if err != nil {
		return err
	}
	if inUse {
		return fmt.Errorf("%w: group %q has bindings", datastore.ErrInUse, g.Name)
	}
	if err := t.q.DeleteGroup(ctx, t.tenant, g.ID); err != nil {
		return err
	}
	t.record("group.delete", groupAudit(g), nil)
	return nil
}

func (t *tenantTx) AddMembers(ctx context.Context, groupID string, subjects []engine.Subject) (err error) {
	defer func() { t.track(err) }()
	g, err := t.manualGroup(ctx, groupID)
	if err != nil {
		return err
	}
	var added []engine.Subject
	for _, s := range subjects {
		_, found, err := t.q.GetSubject(ctx, t.tenant, s)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: subject %v", datastore.ErrNotFound, s)
		}
		ok, err := t.q.AddMember(ctx, t.tenant, g.ID, s)
		if err != nil {
			return err
		}
		if ok {
			added = append(added, s)
		}
	}
	if len(added) > 0 {
		t.record("group.members", nil, membersPayload{GroupID: g.ID, Added: refs(added)})
	}
	return nil
}

func (t *tenantTx) RemoveMembers(ctx context.Context, groupID string, subjects []engine.Subject) (err error) {
	defer func() { t.track(err) }()
	g, err := t.manualGroup(ctx, groupID)
	if err != nil {
		return err
	}
	var removed []engine.Subject
	for _, s := range subjects {
		ok, err := t.q.RemoveMember(ctx, t.tenant, g.ID, s)
		if err != nil {
			return err
		}
		if ok {
			removed = append(removed, s)
		}
	}
	if len(removed) > 0 {
		t.record("group.members", nil, membersPayload{GroupID: g.ID, Removed: refs(removed)})
	}
	return nil
}

// manualGroup finds a group this API may change: a manual one.
func (t *tenantTx) manualGroup(ctx context.Context, groupID string) (datastore.Group, error) {
	id, err := canonicalID("group", groupID)
	if err != nil {
		return datastore.Group{}, err
	}
	g, found, err := t.q.GetGroup(ctx, t.tenant, id)
	if err != nil {
		return datastore.Group{}, err
	}
	if !found {
		return datastore.Group{}, fmt.Errorf("%w: group %s", datastore.ErrNotFound, id)
	}
	if g.Source != datastore.GroupManual {
		return datastore.Group{}, fmt.Errorf("%w: group %q is %s", datastore.ErrReadOnly, g.Name, g.Source)
	}
	return g, nil
}

func (t *tenantTx) checkGroupName(ctx context.Context, name string) error {
	if err := checkName("group", name); err != nil {
		return err
	}
	if strings.EqualFold(name, Everyone) {
		return fmt.Errorf("%w: %q is built in", datastore.ErrConflict, Everyone)
	}
	taken, err := t.q.ManualGroupNamed(ctx, t.tenant, name)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("%w: group %q", datastore.ErrConflict, name)
	}
	return nil
}

// Subjects

func (t *tenantTx) AddSubject(ctx context.Context, spec datastore.SubjectSpec) (_ datastore.Subject, err error) {
	defer func() { t.track(err) }()
	if err := checkSubject(spec.Subject); err != nil {
		return datastore.Subject{}, err
	}
	s := datastore.Subject{
		SubjectRecord: engine.SubjectRecord{Subject: spec.Subject, Active: true},
		Source:        datastore.SubjectManual,
		DisplayName:   spec.DisplayName,
		Email:         spec.Email,
	}
	inserted, err := t.q.InsertSubject(ctx, t.tenant, s)
	if err != nil {
		return datastore.Subject{}, err
	}
	if !inserted {
		return datastore.Subject{}, fmt.Errorf("%w: subject %v", datastore.ErrConflict, spec.Subject)
	}
	t.record("subject.create", nil, subjectAudit(s))
	return s, nil
}

func (t *tenantTx) SetSubjectActive(ctx context.Context, s engine.Subject, active bool) (_ datastore.Subject, err error) {
	defer func() { t.track(err) }()
	before, err := t.editableSubject(ctx, s)
	if err != nil {
		return datastore.Subject{}, err
	}
	if before.Active == active {
		return before, nil
	}
	if err := t.q.SetSubjectActive(ctx, t.tenant, s, active); err != nil {
		return datastore.Subject{}, err
	}
	after := before
	after.Active = active
	t.record("subject.update", subjectAudit(before), subjectAudit(after))
	return after, nil
}

func (t *tenantTx) UpdateSubject(ctx context.Context, spec datastore.SubjectSpec) (_ datastore.Subject, err error) {
	defer func() { t.track(err) }()
	before, err := t.editableSubject(ctx, spec.Subject)
	if err != nil {
		return datastore.Subject{}, err
	}
	if before.DisplayName == spec.DisplayName && before.Email == spec.Email {
		return before, nil
	}
	if err := t.q.SetSubjectDetails(ctx, t.tenant, spec.Subject, spec.DisplayName, spec.Email); err != nil {
		return datastore.Subject{}, err
	}
	after := before
	after.DisplayName, after.Email = spec.DisplayName, spec.Email
	t.record("subject.update", subjectAudit(before), subjectAudit(after))
	return after, nil
}

// editableSubject returns a stored subject the admin API may change, one not
// synced from the directory.
func (t *tenantTx) editableSubject(ctx context.Context, s engine.Subject) (datastore.Subject, error) {
	subject, found, err := t.q.GetSubject(ctx, t.tenant, s)
	if err != nil {
		return datastore.Subject{}, err
	}
	if !found {
		return datastore.Subject{}, fmt.Errorf("%w: subject %v", datastore.ErrNotFound, s)
	}
	if subject.Source == datastore.SubjectDirectory || subject.Source == datastore.SubjectSCIM {
		return datastore.Subject{}, fmt.Errorf("%w: subject %v is synced from the directory", datastore.ErrReadOnly, s)
	}
	return subject, nil
}

func checkSubject(s engine.Subject) error {
	if (s.Type != engine.User && s.Type != engine.Service) || s.ID == "" {
		return fmt.Errorf("%w: subject %v", datastore.ErrInvalid, s)
	}
	return nil
}

// checkName refuses an empty name, or one with leading or trailing space
// that would read the same as another.
func checkName(what, name string) error {
	if name == "" || strings.TrimSpace(name) != name {
		return fmt.Errorf("%w: %s name %q", datastore.ErrInvalid, what, name)
	}
	return nil
}
