package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/datastore/internal/write"
	"github.com/galaxy-io/latchkey/datastore/sqlite/sqlcgen"
	"github.com/galaxy-io/latchkey/engine"
)

// write runs fn in one transaction. The store has a single connection, so
// writes already run one at a time.
func (s *Store) write(ctx context.Context, fn func(q write.Queries) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("datastore/sqlite: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(queries{sqlcgen.New(tx)}); err != nil {
		return fmt.Errorf("datastore/sqlite: write: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("datastore/sqlite: commit: %w", err)
	}
	return nil
}

// queries adapts the generated queries to write.Queries.
type queries struct{ q *sqlcgen.Queries }

var _ write.Queries = queries{}

// found turns "no rows" into a false found, and keeps other errors.
func found(err error) (bool, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func text(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func jsonText(b []byte) sql.NullString { return sql.NullString{String: string(b), Valid: b != nil} }

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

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

// InsertAudits and the other set calls loop over one-row queries. SQLite
// runs in process, so a statement per row costs no round trip.
func (q queries) InsertAudits(ctx context.Context, entries []write.Audit) error {
	for _, a := range entries {
		if err := q.q.InsertAudit(ctx, sqlcgen.InsertAuditParams{
			TenantID:     text(a.TenantID),
			Revision:     a.Revision,
			Actor:        a.Actor,
			Impersonator: text(a.Impersonator),
			Operation:    a.Operation,
			Before:       jsonText(a.Before),
			After:        jsonText(a.After),
		}); err != nil {
			return err
		}
	}
	return nil
}

// Notify does nothing: one process owns the file and reloads after its own
// writes.
func (q queries) Notify(context.Context, string) error { return nil }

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
	name, err := q.q.DomainWithDBRole(ctx, text(role))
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
	var actions []string
	if err := json.Unmarshal([]byte(k.Actions), &actions); err != nil {
		return engine.Kind{}, false, fmt.Errorf("kind %s actions: %w", k.Name, err)
	}
	return policy.Kind(k.Name, actions, k.AdminOnly != 0, k.ResourceScoped != 0, k.ParentKind.String, k.DisplayName.String, k.RetiredAt.Valid), true, nil
}

func (q queries) UpsertKind(ctx context.Context, domain string, k engine.Kind) error {
	actions, err := json.Marshal(k.Actions)
	if err != nil {
		return err
	}
	return q.q.UpsertKind(ctx, sqlcgen.UpsertKindParams{
		Name:           k.Name,
		Domain:         domain,
		Actions:        string(actions),
		AdminOnly:      flag(k.AdminOnly),
		ResourceScoped: flag(k.ResourceScoped),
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
	n, err := q.q.ActionInUse(ctx, sqlcgen.ActionInUseParams{Kind: kind, Action: string(a)})
	return n != 0, err
}

func (q queries) KindHasBindings(ctx context.Context, kind string) (bool, error) {
	n, err := q.q.KindHasBindings(ctx, kind)
	return n != 0, err
}

func (q queries) KindInUse(ctx context.Context, kind string) (bool, error) {
	n, err := q.q.KindInUse(ctx, kind)
	return n != 0, err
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
	n, err := q.q.RoleHasBindings(ctx, sqlcgen.RoleHasBindingsParams{TenantID: tenant, RoleID: id})
	return n != 0, err
}

func (q queries) FindBinding(ctx context.Context, tenant string, b engine.Binding) (datastore.Binding, bool, error) {
	row, err := q.q.FindBinding(ctx, sqlcgen.FindBindingParams{
		TenantID: tenant, RoleID: b.RoleID, MemberType: string(b.MemberType), MemberID: b.MemberID,
		Kind: text(b.Kind), ResourceID: text(b.ResourceID),
	})
	if ok, err := found(err); !ok {
		return datastore.Binding{}, false, err
	}
	stored, err := toBinding(row)
	return stored, err == nil, err
}

func (q queries) InsertBinding(ctx context.Context, tenant string, b engine.Binding, createdBy string) (datastore.Binding, error) {
	row, err := q.q.InsertBinding(ctx, sqlcgen.InsertBindingParams{
		TenantID: tenant, ID: b.ID, RoleID: b.RoleID, MemberType: string(b.MemberType), MemberID: b.MemberID,
		Kind: text(b.Kind), ResourceID: text(b.ResourceID), CreatedBy: createdBy,
	})
	if err != nil {
		return datastore.Binding{}, err
	}
	return toBinding(row)
}

func (q queries) DeleteBinding(ctx context.Context, tenant, id string) (datastore.Binding, bool, error) {
	row, err := q.q.DeleteBinding(ctx, sqlcgen.DeleteBindingParams{TenantID: tenant, ID: id})
	if ok, err := found(err); !ok {
		return datastore.Binding{}, false, err
	}
	stored, err := toBinding(row)
	return stored, err == nil, err
}

// toBinding converts a binding row. created_at is the column default's
// format, '%Y-%m-%dT%H:%M:%fZ'.
func toBinding(b *sqlcgen.Binding) (datastore.Binding, error) {
	created, err := time.Parse(time.RFC3339Nano, b.CreatedAt)
	if err != nil {
		return datastore.Binding{}, fmt.Errorf("binding %s created_at: %w", b.ID, err)
	}
	return datastore.Binding{
		Binding: engine.Binding{
			ID: b.ID, RoleID: b.RoleID, MemberType: engine.MemberType(b.MemberType), MemberID: b.MemberID,
			Kind: b.Kind.String, ResourceID: b.ResourceID.String,
		},
		CreatedBy: b.CreatedBy,
		CreatedAt: created,
	}, nil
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
	n, err := q.q.ManualGroupNamed(ctx, sqlcgen.ManualGroupNamedParams{TenantID: tenant, Name: name})
	return n != 0, err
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
	n, err := q.q.GroupHasBindings(ctx, sqlcgen.GroupHasBindingsParams{TenantID: tenant, MemberID: id})
	return n != 0, err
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
		SubjectRecord: engine.SubjectRecord{Subject: s, Active: row.Active != 0},
		Source:        datastore.SubjectSource(row.Source),
		DisplayName:   row.DisplayName.String,
		Email:         row.Email.String,
	}, true, nil
}

func (q queries) InsertSubject(ctx context.Context, tenant string, s datastore.Subject) (bool, error) {
	n, err := q.q.InsertSubject(ctx, sqlcgen.InsertSubjectParams{
		TenantID: tenant, Type: string(s.Subject.Type), ID: s.Subject.ID, Source: string(s.Source), Active: flag(s.Active),
		DisplayName: text(s.DisplayName), Email: text(s.Email),
	})
	return n > 0, err
}

func (q queries) SetSubjectActive(ctx context.Context, tenant string, s engine.Subject, active bool) error {
	return q.q.SetSubjectActive(ctx, sqlcgen.SetSubjectActiveParams{TenantID: tenant, Type: string(s.Type), ID: s.ID, Active: flag(active)})
}

func (q queries) SetSubjectDetails(ctx context.Context, tenant string, s engine.Subject, displayName, email string) error {
	return q.q.SetSubjectDetails(ctx, sqlcgen.SetSubjectDetailsParams{
		TenantID: tenant, Type: string(s.Type), ID: s.ID, DisplayName: text(displayName), Email: text(email),
	})
}

func (q queries) DirectorySubjects(ctx context.Context, tenant string, subjects []engine.Subject) ([]write.DirectorySubject, error) {
	out := make([]write.DirectorySubject, 0, len(subjects))
	for _, s := range subjects {
		row, err := q.q.GetSubject(ctx, sqlcgen.GetSubjectParams{TenantID: tenant, Type: string(s.Type), ID: s.ID})
		ok, err := found(err)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		out = append(out, write.DirectorySubject{
			Subject: datastore.Subject{
				SubjectRecord: engine.SubjectRecord{Subject: s, Active: row.Active != 0},
				Source:        datastore.SubjectSource(row.Source),
				DisplayName:   row.DisplayName.String,
				Email:         row.Email.String,
			},
			Version: row.SourceVersion.Int64,
		})
	}
	return out, nil
}

func (q queries) DirectoryGroups(ctx context.Context, tenant string, externalIDs []string) ([]write.DirectoryGroup, error) {
	out := make([]write.DirectoryGroup, 0, len(externalIDs))
	for _, id := range externalIDs {
		g, err := q.q.GetDirectoryGroup(ctx, sqlcgen.GetDirectoryGroupParams{TenantID: tenant, ExternalID: id})
		ok, err := found(err)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		out = append(out, write.DirectoryGroup{
			Group: datastore.Group{
				Group:      engine.Group{ID: g.ID, Name: g.Name},
				Source:     datastore.GroupDirectory,
				ExternalID: g.ExternalID.String,
			},
			Version: g.SourceVersion.Int64,
			Deleted: g.DeletedAt.Valid,
		})
	}
	return out, nil
}

func (q queries) Memberships(ctx context.Context, tenant string, members []write.Membership) ([]write.Membership, error) {
	var out []write.Membership
	for _, m := range members {
		n, err := q.q.MemberExists(ctx, sqlcgen.MemberExistsParams{
			TenantID: tenant, GroupID: m.GroupID, SubjectType: string(m.Subject.Type), SubjectID: m.Subject.ID,
		})
		if err != nil {
			return nil, err
		}
		if n != 0 {
			out = append(out, m)
		}
	}
	return out, nil
}

func (q queries) PutDirectorySubjects(ctx context.Context, tenant string, subjects []write.DirectorySubject) error {
	for _, s := range subjects {
		if err := q.q.UpsertDirectorySubject(ctx, sqlcgen.UpsertDirectorySubjectParams{
			TenantID: tenant, Type: string(s.Subject.Subject.Type), ID: s.Subject.Subject.ID, Active: flag(s.Active),
			SourceVersion: s.Version, DisplayName: text(s.DisplayName), Email: text(s.Email),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (q queries) PutDirectoryGroups(ctx context.Context, tenant string, groups []write.DirectoryGroup) error {
	for _, g := range groups {
		var err error
		if g.Deleted && g.KeepDeletedAt {
			err = q.q.UpdateDeletedGroup(ctx, sqlcgen.UpdateDeletedGroupParams{
				Name: g.Name, SourceVersion: g.Version, TenantID: tenant, ID: g.ID,
			})
		} else {
			err = q.q.PutDirectoryGroup(ctx, sqlcgen.PutDirectoryGroupParams{
				TenantID: tenant, ID: g.ID, Name: g.Name, ExternalID: g.ExternalID, SourceVersion: g.Version, Deleted: flag(g.Deleted),
			})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (q queries) ClearGroupMembers(ctx context.Context, tenant string, groupIDs []string) error {
	for _, id := range groupIDs {
		if err := q.q.DeleteGroupMembers(ctx, sqlcgen.DeleteGroupMembersParams{TenantID: tenant, GroupID: id}); err != nil {
			return err
		}
	}
	return nil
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
	for _, m := range members {
		if _, err := q.AddMember(ctx, tenant, m.GroupID, m.Subject); err != nil {
			return err
		}
	}
	return nil
}

func (q queries) RemoveMembers(ctx context.Context, tenant string, members []write.Membership) error {
	for _, m := range members {
		if _, err := q.RemoveMember(ctx, tenant, m.GroupID, m.Subject); err != nil {
			return err
		}
	}
	return nil
}
