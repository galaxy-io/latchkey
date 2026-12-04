package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/datastore/internal/write"
	"github.com/galaxy-io/latchkey/datastore/postgres/sqlcgen"
	"github.com/galaxy-io/latchkey/engine"
)

// write runs fn in one READ COMMITTED transaction. Writers serialize on the
// row locks write.Queries takes, so each statement must see the latest
// committed rows, not a snapshot from the start.
func (s *Store) write(ctx context.Context, fn func(q write.Queries) error) error {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		return fn(queries{sqlcgen.New(tx)})
	})
	if err != nil {
		return fmt.Errorf("datastore/postgres: write: %w", err)
	}
	return nil
}

// queries adapts the generated queries to write.Queries.
type queries struct{ q *sqlcgen.Queries }

var _ write.Queries = queries{}

// found turns "no rows" into a false found, and keeps other errors.
func found(err error) (bool, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func (q queries) LockTenant(ctx context.Context, tenant string) (int64, bool, error) {
	rev, err := q.q.LockTenant(ctx, tenant)
	ok, err := found(err)
	return rev, ok, err
}

func (q queries) BumpTenant(ctx context.Context, tenant string) (int64, error) {
	return q.q.BumpTenant(ctx, tenant)
}

func (q queries) InsertTenant(ctx context.Context, tenant string) (bool, error) {
	n, err := q.q.InsertTenant(ctx, tenant)
	return n > 0, err
}

func (q queries) LockInstance(ctx context.Context) (int64, error) { return q.q.LockInstance(ctx) }

func (q queries) BumpInstance(ctx context.Context) (int64, error) { return q.q.BumpInstance(ctx) }

func (q queries) InsertAudits(ctx context.Context, entries []write.Audit) error {
	arg := sqlcgen.InsertAuditsParams{
		TenantIds: make([]string, len(entries)), Revisions: make([]int64, len(entries)), Actors: make([]string, len(entries)),
		Impersonators: make([]string, len(entries)), Operations: make([]string, len(entries)),
		Befores: make([]string, len(entries)), Afters: make([]string, len(entries)),
	}
	for i, a := range entries {
		arg.TenantIds[i], arg.Revisions[i], arg.Actors[i], arg.Impersonators[i] = a.TenantID, a.Revision, a.Actor, a.Impersonator
		arg.Operations[i], arg.Befores[i], arg.Afters[i] = a.Operation, string(a.Before), string(a.After)
	}
	return q.q.InsertAudits(ctx, arg)
}

func (q queries) Notify(ctx context.Context, payload string) error { return q.q.Notify(ctx, payload) }

func (q queries) GetDomain(ctx context.Context, name string) (write.Domain, bool, error) {
	d, err := q.q.GetDomain(ctx, name)
	if ok, err := found(err); !ok {
		return write.Domain{}, false, err
	}
	return write.Domain{
		Name:          d.Name,
		Owner:         engine.Subject{Type: engine.SubjectType(d.OwnerType), ID: d.OwnerID},
		NewestVersion: d.NewestVersion.String,
		DisplayName:   d.DisplayName.String,
		LogoURL:       d.LogoUrl.String,
		DBRole:        d.DbRole.String,
	}, true, nil
}

func (q queries) SetDomainDisplay(ctx context.Context, name, displayName, logoURL string) error {
	return q.q.SetDomainDisplay(ctx, sqlcgen.SetDomainDisplayParams{Name: name, DisplayName: text(displayName), LogoUrl: text(logoURL)})
}

func (q queries) DomainWithDBRole(ctx context.Context, role string) (string, bool, error) {
	name, err := q.q.DomainWithDBRole(ctx, role)
	if ok, err := found(err); !ok {
		return "", false, err
	}
	return name, true, nil
}

func (q queries) SetDomainDBRole(ctx context.Context, name, role string) error {
	return q.q.SetDomainDBRole(ctx, sqlcgen.SetDomainDBRoleParams{Name: name, DbRole: text(role)})
}

func (q queries) UpsertDomainOwner(ctx context.Context, name string, owner engine.Subject) error {
	return q.q.UpsertDomainOwner(ctx, sqlcgen.UpsertDomainOwnerParams{Name: name, OwnerType: string(owner.Type), OwnerID: owner.ID})
}

func (q queries) SetDomainVersion(ctx context.Context, name, version string) error {
	return q.q.SetDomainVersion(ctx, sqlcgen.SetDomainVersionParams{Name: name, Version: version})
}

func (q queries) GetKind(ctx context.Context, name string) (engine.Kind, bool, error) {
	k, err := q.q.GetKind(ctx, name)
	if ok, err := found(err); !ok {
		return engine.Kind{}, false, err
	}
	return policy.Kind(k.Name, k.Actions, k.AdminOnly, k.ResourceScoped, k.ParentKind.String, k.DisplayName.String, k.RetiredAt.Valid), true, nil
}

func (q queries) UpsertKind(ctx context.Context, domain string, k engine.Kind) error {
	actions := make([]string, len(k.Actions))
	for i, a := range k.Actions {
		actions[i] = string(a)
	}
	return q.q.UpsertKind(ctx, sqlcgen.UpsertKindParams{
		Name:           k.Name,
		Domain:         domain,
		Actions:        actions,
		AdminOnly:      k.AdminOnly,
		ResourceScoped: k.ResourceScoped,
		ParentKind:     text(k.ParentKind),
		DisplayName:    text(k.DisplayName),
	})
}

func (q queries) SetKindRetired(ctx context.Context, name string, retired bool) error {
	if retired {
		return q.q.RetireKind(ctx, name)
	}
	return q.q.RestoreKind(ctx, name)
}

func (q queries) ActionInUse(ctx context.Context, kind string, a engine.Action) (bool, error) {
	return q.q.ActionInUse(ctx, sqlcgen.ActionInUseParams{Kind: kind, Action: string(a)})
}

func (q queries) KindHasBindings(ctx context.Context, kind string) (bool, error) {
	return q.q.KindHasBindings(ctx, kind)
}

func (q queries) KindInUse(ctx context.Context, kind string) (bool, error) {
	return q.q.KindInUse(ctx, kind)
}

func (q queries) GetRole(ctx context.Context, tenant, name string) (datastore.Role, bool, error) {
	r, err := q.q.GetRole(ctx, sqlcgen.GetRoleParams{TenantID: tenant, Name: name})
	if ok, err := found(err); !ok {
		return datastore.Role{}, false, err
	}
	perms, err := q.q.GetRolePermissions(ctx, r.ID)
	if err != nil {
		return datastore.Role{}, false, err
	}
	role := datastore.Role{Role: engine.Role{ID: r.ID, Name: r.Name}, Description: r.Description.String}
	for _, p := range perms {
		role.Permissions = append(role.Permissions, engine.Permission{KindPattern: p.KindPattern, Action: engine.Action(p.Action)})
	}
	return role, true, nil
}

func (q queries) InsertRole(ctx context.Context, tenant string, r datastore.Role, createdBy string) error {
	if err := q.q.InsertRole(ctx, sqlcgen.InsertRoleParams{
		ID: r.ID, TenantID: tenant, Name: r.Name, Description: r.Description, CreatedBy: createdBy,
	}); err != nil {
		return err
	}
	return q.insertPermissions(ctx, r)
}

func (q queries) ReplaceRole(ctx context.Context, tenant string, r datastore.Role) error {
	n, err := q.q.UpdateRoleDescription(ctx, sqlcgen.UpdateRoleDescriptionParams{TenantID: tenant, ID: r.ID, Description: r.Description})
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: role %s", datastore.ErrNotFound, r.ID)
	}
	if err := q.q.DeleteRolePermissions(ctx, r.ID); err != nil {
		return err
	}
	return q.insertPermissions(ctx, r)
}

func (q queries) insertPermissions(ctx context.Context, r datastore.Role) error {
	for _, p := range r.Permissions {
		if err := q.q.InsertRolePermission(ctx, sqlcgen.InsertRolePermissionParams{
			RoleID: r.ID, KindPattern: p.KindPattern, Action: string(p.Action),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (q queries) DeleteRole(ctx context.Context, tenant, id string) error {
	n, err := q.q.DeleteRole(ctx, sqlcgen.DeleteRoleParams{TenantID: tenant, ID: id})
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: role %s", datastore.ErrNotFound, id)
	}
	return nil
}

func (q queries) RoleHasBindings(ctx context.Context, tenant, id string) (bool, error) {
	return q.q.RoleHasBindings(ctx, sqlcgen.RoleHasBindingsParams{TenantID: tenant, RoleID: id})
}

func (q queries) FindBinding(ctx context.Context, tenant string, b engine.Binding) (datastore.Binding, bool, error) {
	row, err := q.q.FindBinding(ctx, sqlcgen.FindBindingParams{
		TenantID: tenant, RoleID: b.RoleID, MemberType: string(b.MemberType), MemberID: b.MemberID,
		Kind: text(b.Kind), ResourceID: text(b.ResourceID),
	})
	if ok, err := found(err); !ok {
		return datastore.Binding{}, false, err
	}
	return toBinding(row), true, nil
}

func (q queries) InsertBinding(ctx context.Context, tenant string, b engine.Binding, createdBy string) (datastore.Binding, error) {
	row, err := q.q.InsertBinding(ctx, sqlcgen.InsertBindingParams{
		TenantID: tenant, ID: b.ID, RoleID: b.RoleID, MemberType: string(b.MemberType), MemberID: b.MemberID,
		Kind: text(b.Kind), ResourceID: text(b.ResourceID), CreatedBy: createdBy,
	})
	if err != nil {
		return datastore.Binding{}, err
	}
	return toBinding(row), nil
}

func (q queries) DeleteBinding(ctx context.Context, tenant, id string) (datastore.Binding, bool, error) {
	row, err := q.q.DeleteBinding(ctx, sqlcgen.DeleteBindingParams{TenantID: tenant, ID: id})
	if ok, err := found(err); !ok {
		return datastore.Binding{}, false, err
	}
	return toBinding(row), true, nil
}

func toBinding(b *sqlcgen.Binding) datastore.Binding {
	return datastore.Binding{
		Binding: engine.Binding{
			ID: b.ID, RoleID: b.RoleID, MemberType: engine.MemberType(b.MemberType), MemberID: b.MemberID,
			Kind: b.Kind.String, ResourceID: b.ResourceID.String,
		},
		CreatedBy: b.CreatedBy,
		CreatedAt: b.CreatedAt.Time,
	}
}

func (q queries) PurgeResource(ctx context.Context, tenant, kind, resourceID string) (int64, error) {
	return q.q.PurgeResource(ctx, sqlcgen.PurgeResourceParams{TenantID: tenant, Kind: kind, ResourceID: resourceID})
}

func (q queries) GetGroup(ctx context.Context, tenant, id string) (datastore.Group, bool, error) {
	g, err := q.q.GetGroup(ctx, sqlcgen.GetGroupParams{TenantID: tenant, ID: id})
	if ok, err := found(err); !ok {
		return datastore.Group{}, false, err
	}
	source := datastore.GroupSource(g.Source)
	return datastore.Group{
		Group:      engine.Group{ID: g.ID, Name: g.Name, Builtin: source == datastore.GroupBuiltin},
		Source:     source,
		ExternalID: g.ExternalID.String,
	}, true, nil
}

func (q queries) ManualGroupNamed(ctx context.Context, tenant, name string) (bool, error) {
	return q.q.ManualGroupNamed(ctx, sqlcgen.ManualGroupNamedParams{TenantID: tenant, Name: name})
}

func (q queries) InsertGroup(ctx context.Context, tenant string, g datastore.Group) error {
	return q.q.InsertGroup(ctx, sqlcgen.InsertGroupParams{TenantID: tenant, ID: g.ID, Name: g.Name, Source: string(g.Source)})
}

func (q queries) RenameGroup(ctx context.Context, tenant, id, name string) error {
	return q.q.RenameGroup(ctx, sqlcgen.RenameGroupParams{TenantID: tenant, ID: id, Name: name})
}

func (q queries) DeleteGroup(ctx context.Context, tenant, id string) error {
	return q.q.DeleteGroup(ctx, sqlcgen.DeleteGroupParams{TenantID: tenant, ID: id})
}

func (q queries) GroupHasBindings(ctx context.Context, tenant, id string) (bool, error) {
	return q.q.GroupHasBindings(ctx, sqlcgen.GroupHasBindingsParams{TenantID: tenant, MemberID: id})
}

func (q queries) AddMember(ctx context.Context, tenant, groupID string, s engine.Subject) (bool, error) {
	n, err := q.q.AddMember(ctx, sqlcgen.AddMemberParams{TenantID: tenant, GroupID: groupID, SubjectType: string(s.Type), SubjectID: s.ID})
	return n > 0, err
}

func (q queries) RemoveMember(ctx context.Context, tenant, groupID string, s engine.Subject) (bool, error) {
	n, err := q.q.RemoveMember(ctx, sqlcgen.RemoveMemberParams{TenantID: tenant, GroupID: groupID, SubjectType: string(s.Type), SubjectID: s.ID})
	return n > 0, err
}

func (q queries) GetSubject(ctx context.Context, tenant string, s engine.Subject) (datastore.Subject, bool, error) {
	row, err := q.q.GetSubject(ctx, sqlcgen.GetSubjectParams{TenantID: tenant, Type: string(s.Type), ID: s.ID})
	if ok, err := found(err); !ok {
		return datastore.Subject{}, false, err
	}
	return datastore.Subject{
		SubjectRecord: engine.SubjectRecord{Subject: s, Active: row.Active},
		Source:        datastore.SubjectSource(row.Source),
		DisplayName:   row.DisplayName.String,
		Email:         row.Email.String,
	}, true, nil
}

func (q queries) InsertSubject(ctx context.Context, tenant string, s datastore.Subject) (bool, error) {
	n, err := q.q.InsertSubject(ctx, sqlcgen.InsertSubjectParams{
		TenantID: tenant, Type: string(s.Subject.Type), ID: s.Subject.ID, Source: string(s.Source), Active: s.Active,
		DisplayName: text(s.DisplayName), Email: text(s.Email),
	})
	return n > 0, err
}

func (q queries) SetSubjectActive(ctx context.Context, tenant string, s engine.Subject, active bool) error {
	return q.q.SetSubjectActive(ctx, sqlcgen.SetSubjectActiveParams{TenantID: tenant, Type: string(s.Type), ID: s.ID, Active: active})
}

func (q queries) SetSubjectDetails(ctx context.Context, tenant string, s engine.Subject, displayName, email string) error {
	return q.q.SetSubjectDetails(ctx, sqlcgen.SetSubjectDetailsParams{
		TenantID: tenant, Type: string(s.Type), ID: s.ID, DisplayName: text(displayName), Email: text(email),
	})
}

func (q queries) DirectorySubjects(ctx context.Context, tenant string, subjects []engine.Subject) ([]write.DirectorySubject, error) {
	types, ids := columns(subjects)
	rows, err := q.q.DirectorySubjects(ctx, sqlcgen.DirectorySubjectsParams{TenantID: tenant, SubjectTypes: types, SubjectIds: ids})
	if err != nil {
		return nil, err
	}
	out := make([]write.DirectorySubject, len(rows))
	for i, row := range rows {
		out[i] = write.DirectorySubject{
			Subject: datastore.Subject{
				SubjectRecord: engine.SubjectRecord{Subject: engine.Subject{Type: engine.SubjectType(row.Type), ID: row.ID}, Active: row.Active},
				Source:        datastore.SubjectSource(row.Source),
				DisplayName:   row.DisplayName.String,
				Email:         row.Email.String,
			},
			Version: row.SourceVersion.Int64,
		}
	}
	return out, nil
}

func (q queries) DirectoryGroups(ctx context.Context, tenant string, externalIDs []string) ([]write.DirectoryGroup, error) {
	rows, err := q.q.DirectoryGroups(ctx, sqlcgen.DirectoryGroupsParams{TenantID: tenant, ExternalIds: externalIDs})
	if err != nil {
		return nil, err
	}
	out := make([]write.DirectoryGroup, len(rows))
	for i, g := range rows {
		out[i] = write.DirectoryGroup{
			Group: datastore.Group{
				Group:      engine.Group{ID: g.ID, Name: g.Name},
				Source:     datastore.GroupDirectory,
				ExternalID: g.ExternalID.String,
			},
			Version: g.SourceVersion.Int64,
			Deleted: g.DeletedAt.Valid,
		}
	}
	return out, nil
}

func (q queries) Memberships(ctx context.Context, tenant string, members []write.Membership) ([]write.Membership, error) {
	groups, types, ids := memberColumns(members)
	rows, err := q.q.Memberships(ctx, sqlcgen.MembershipsParams{TenantID: tenant, GroupIds: groups, SubjectTypes: types, SubjectIds: ids})
	if err != nil {
		return nil, err
	}
	out := make([]write.Membership, len(rows))
	for i, r := range rows {
		out[i] = write.Membership{GroupID: r.GroupID, Subject: engine.Subject{Type: engine.SubjectType(r.SubjectType), ID: r.SubjectID}}
	}
	return out, nil
}

func (q queries) PutDirectorySubjects(ctx context.Context, tenant string, subjects []write.DirectorySubject) error {
	n := len(subjects)
	arg := sqlcgen.PutDirectorySubjectsParams{
		TenantID: tenant, Types: make([]string, n), Ids: make([]string, n), Actives: make([]bool, n),
		SourceVersions: make([]int64, n), DisplayNames: make([]string, n), Emails: make([]string, n),
	}
	for i, s := range subjects {
		arg.Types[i], arg.Ids[i], arg.Actives[i] = string(s.Subject.Subject.Type), s.Subject.Subject.ID, s.Active
		arg.SourceVersions[i], arg.DisplayNames[i], arg.Emails[i] = s.Version, s.DisplayName, s.Email
	}
	return q.q.PutDirectorySubjects(ctx, arg)
}

func (q queries) PutDirectoryGroups(ctx context.Context, tenant string, groups []write.DirectoryGroup) error {
	n := len(groups)
	arg := sqlcgen.PutDirectoryGroupsParams{
		TenantID: tenant, Ids: make([]string, n), Names: make([]string, n), ExternalIds: make([]string, n),
		SourceVersions: make([]int64, n), Deleted: make([]bool, n), KeepIds: []string{},
	}
	for i, g := range groups {
		arg.Ids[i], arg.Names[i], arg.ExternalIds[i] = g.ID, g.Name, g.ExternalID
		arg.SourceVersions[i], arg.Deleted[i] = g.Version, g.Deleted
		if g.KeepDeletedAt {
			arg.KeepIds = append(arg.KeepIds, g.ID)
		}
	}
	return q.q.PutDirectoryGroups(ctx, arg)
}

func (q queries) ClearGroupMembers(ctx context.Context, tenant string, groupIDs []string) error {
	return q.q.ClearGroupMembers(ctx, sqlcgen.ClearGroupMembersParams{TenantID: tenant, GroupIds: groupIDs})
}

func (q queries) GroupMembers(ctx context.Context, tenant, groupID string) ([]engine.Subject, error) {
	rows, err := q.q.GroupMembers(ctx, sqlcgen.GroupMembersParams{TenantID: tenant, GroupID: groupID})
	if err != nil {
		return nil, err
	}
	out := make([]engine.Subject, len(rows))
	for i, r := range rows {
		out[i] = engine.Subject{Type: engine.SubjectType(r.SubjectType), ID: r.SubjectID}
	}
	return out, nil
}

func (q queries) AddMembers(ctx context.Context, tenant string, members []write.Membership) error {
	groups, types, ids := memberColumns(members)
	return q.q.AddMembers(ctx, sqlcgen.AddMembersParams{TenantID: tenant, GroupIds: groups, SubjectTypes: types, SubjectIds: ids})
}

func (q queries) RemoveMembers(ctx context.Context, tenant string, members []write.Membership) error {
	groups, types, ids := memberColumns(members)
	return q.q.RemoveMembers(ctx, sqlcgen.RemoveMembersParams{TenantID: tenant, GroupIds: groups, SubjectTypes: types, SubjectIds: ids})
}

// columns splits subjects into the type and id arrays the set statements
// unnest. Neither is ever nil, so an empty list sends empty arrays.
func columns(subjects []engine.Subject) (types, ids []string) {
	types, ids = make([]string, len(subjects)), make([]string, len(subjects))
	for i, s := range subjects {
		types[i], ids[i] = string(s.Type), s.ID
	}
	return types, ids
}

// memberColumns splits memberships into group id, type and id arrays, as
// columns does.
func memberColumns(members []write.Membership) (groups, types, ids []string) {
	groups, types, ids = make([]string, len(members)), make([]string, len(members)), make([]string, len(members))
	for i, m := range members {
		groups[i], types[i], ids[i] = m.GroupID, string(m.Subject.Type), m.Subject.ID
	}
	return groups, types, ids
}
