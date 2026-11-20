package postgres

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/write"
	"github.com/galaxy-io/latchkey/datastore/postgres/sqlcgen"
	"github.com/galaxy-io/latchkey/engine"
)

// readTenant runs fn in one read-only REPEATABLE READ transaction, so every
// statement sees the database as the first one did: a page, its total and
// the revision agree.
func (s *Store) readTenant(ctx context.Context, fn func(q write.Queries) error) error {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return fn(queries{sqlcgen.New(tx)})
	})
	if err != nil {
		return fmt.Errorf("datastore/postgres: read: %w", err)
	}
	return nil
}

// page converts a page to the queries' limit and offset.
func page(p datastore.Page) (lim, off int32) {
	return int32(p.Limit), int32(p.Offset) //nolint:gosec // checkPage caps both at 2^31-1
}

func (q queries) TenantRevision(ctx context.Context, tenant string) (int64, bool, error) {
	rev, err := q.q.TenantRevision(ctx, tenant)
	ok, err := found(err)
	return rev, ok, err
}

func (q queries) IsAdmin(ctx context.Context, tenant string, s engine.Subject) (bool, error) {
	ok, err := q.q.AdminExists(ctx, sqlcgen.AdminExistsParams{TenantID: tenant, Type: string(s.Type), ID: s.ID, AdminRoleID: engine.AdminRoleID})
	return ok, err
}

// HasAdmin is AdminExists with no subject named: any Admin of the tenant.
func (q queries) HasAdmin(ctx context.Context, tenant string) (bool, error) {
	ok, err := q.q.AdminExists(ctx, sqlcgen.AdminExistsParams{TenantID: tenant, AdminRoleID: engine.AdminRoleID})
	return ok, err
}

// ListRoles reads one page of roles, then every custom role's permissions
// in the tenant at once, rather than one query per role.
func (q queries) ListRoles(ctx context.Context, tenant string, p datastore.Page) ([]datastore.Role, int, error) {
	lim, off := page(p)
	rows, err := q.q.ListRolesPage(ctx, sqlcgen.ListRolesPageParams{TenantID: tenant, Lim: lim, Off: off})
	if err != nil {
		return nil, 0, err
	}
	perms, err := q.q.ListRolePermissions(ctx, text(tenant))
	if err != nil {
		return nil, 0, err
	}
	byRole := map[string][]engine.Permission{}
	for _, p := range perms {
		byRole[p.RoleID] = append(byRole[p.RoleID], engine.Permission{KindPattern: p.KindPattern, Action: engine.Action(p.Action)})
	}
	roles := make([]datastore.Role, 0, len(rows))
	for _, r := range rows {
		roles = append(roles, datastore.Role{
			Role:        engine.Role{ID: r.ID, Name: r.Name, Permissions: byRole[r.ID]},
			Description: r.Description.String,
		})
	}
	total, err := q.q.CountRoles(ctx, tenant)
	return roles, int(total), err
}

// bindingScope is the scope filter as the queries take it: ”, 'tenant' or
// 'resource'.
func bindingScope(f datastore.BindingFilter) string {
	switch {
	case f.TenantScope:
		return "tenant"
	case f.Kind != "":
		return "resource"
	}
	return ""
}

func (q queries) ListBindings(ctx context.Context, tenant string, f datastore.BindingFilter, p datastore.Page) ([]datastore.Binding, int, error) {
	lim, off := page(p)
	rows, err := q.q.ListBindingsPage(ctx, sqlcgen.ListBindingsPageParams{
		TenantID: tenant, Role: f.Role, MemberType: string(f.MemberType), MemberID: f.MemberID,
		Scope: bindingScope(f), Kind: f.Kind, ResourceID: f.ResourceID, Lim: lim, Off: off,
	})
	if err != nil {
		return nil, 0, err
	}
	bindings := make([]datastore.Binding, 0, len(rows))
	for _, r := range rows {
		created := r.CreatedAt.Time
		bindings = append(bindings, datastore.Binding{
			Binding: engine.Binding{
				ID: r.ID, RoleID: r.RoleID, MemberType: engine.MemberType(r.MemberType), MemberID: r.MemberID,
				Kind: r.Kind.String, ResourceID: r.ResourceID.String,
			},
			Role:      r.RoleName,
			CreatedBy: r.CreatedBy,
			CreatedAt: created,
		})
	}
	total, err := q.q.CountBindings(ctx, sqlcgen.CountBindingsParams{
		TenantID: tenant, Role: f.Role, MemberType: string(f.MemberType), MemberID: f.MemberID,
		Scope: bindingScope(f), Kind: f.Kind, ResourceID: f.ResourceID,
	})
	return bindings, int(total), err
}

func (q queries) ListGroups(ctx context.Context, tenant, search string, p datastore.Page) ([]datastore.Group, int, error) {
	lim, off := page(p)
	rows, err := q.q.ListGroupsPage(ctx, sqlcgen.ListGroupsPageParams{TenantID: tenant, Search: search, Lim: lim, Off: off})
	if err != nil {
		return nil, 0, err
	}
	groups := make([]datastore.Group, 0, len(rows))
	for _, r := range rows {
		source := datastore.GroupSource(r.Source)
		groups = append(groups, datastore.Group{
			Group:      engine.Group{ID: r.ID, Name: r.Name, Builtin: source == datastore.GroupBuiltin},
			Source:     source,
			ExternalID: r.ExternalID.String,
		})
	}
	total, err := q.q.CountGroups(ctx, sqlcgen.CountGroupsParams{TenantID: tenant, Search: search})
	return groups, int(total), err
}

func (q queries) ListGroupMembers(ctx context.Context, tenant, groupID string, p datastore.Page) ([]engine.Subject, int, error) {
	lim, off := page(p)
	rows, err := q.q.ListGroupMembersPage(ctx, sqlcgen.ListGroupMembersPageParams{TenantID: tenant, GroupID: groupID, Lim: lim, Off: off})
	if err != nil {
		return nil, 0, err
	}
	members := make([]engine.Subject, 0, len(rows))
	for _, r := range rows {
		members = append(members, engine.Subject{Type: engine.SubjectType(r.SubjectType), ID: r.SubjectID})
	}
	total, err := q.q.CountGroupMembers(ctx, sqlcgen.CountGroupMembersParams{TenantID: tenant, GroupID: groupID})
	return members, int(total), err
}

func (q queries) ListActiveUsers(ctx context.Context, tenant string, p datastore.Page) ([]engine.Subject, int, error) {
	lim, off := page(p)
	ids, err := q.q.ListActiveUsersPage(ctx, sqlcgen.ListActiveUsersPageParams{TenantID: tenant, Lim: lim, Off: off})
	if err != nil {
		return nil, 0, err
	}
	users := make([]engine.Subject, 0, len(ids))
	for _, id := range ids {
		users = append(users, engine.Subject{Type: engine.User, ID: id})
	}
	total, err := q.q.CountActiveUsers(ctx, tenant)
	return users, int(total), err
}

func (q queries) ListSubjects(ctx context.Context, tenant, search string, p datastore.Page) ([]datastore.Subject, int, error) {
	lim, off := page(p)
	rows, err := q.q.ListSubjectsPage(ctx, sqlcgen.ListSubjectsPageParams{TenantID: tenant, Search: search, Lim: lim, Off: off})
	if err != nil {
		return nil, 0, err
	}
	subjects := make([]datastore.Subject, 0, len(rows))
	for _, r := range rows {
		subjects = append(subjects, datastore.Subject{
			SubjectRecord: engine.SubjectRecord{Subject: engine.Subject{Type: engine.SubjectType(r.Type), ID: r.ID}, Active: r.Active},
			Source:        datastore.SubjectSource(r.Source),
			DisplayName:   r.DisplayName.String,
			Email:         r.Email.String,
		})
	}
	total, err := q.q.CountSubjects(ctx, sqlcgen.CountSubjectsParams{TenantID: tenant, Search: search})
	return subjects, int(total), err
}

func (q queries) ListTenantAudit(ctx context.Context, tenant string, f datastore.AuditFilter, p datastore.Page) ([]datastore.AuditEntry, int, error) {
	lim, off := page(p)
	since := auditSince(f.Since)
	rows, err := q.q.ListTenantAuditPage(ctx, sqlcgen.ListTenantAuditPageParams{
		TenantID: tenant, Since: since, Actor: f.Actor, Entity: f.Entity, Off: off, Lim: lim,
	})
	if err != nil {
		return nil, 0, err
	}
	total, err := q.q.CountTenantAudit(ctx, sqlcgen.CountTenantAuditParams{TenantID: tenant, Since: since, Actor: f.Actor, Entity: f.Entity})
	return auditEntries(rows), int(total), err
}

func (q queries) ListInstanceAudit(ctx context.Context, f datastore.AuditFilter, p datastore.Page) ([]datastore.AuditEntry, int, error) {
	lim, off := page(p)
	since := auditSince(f.Since)
	rows, err := q.q.ListInstanceAuditPage(ctx, sqlcgen.ListInstanceAuditPageParams{
		Since: since, Actor: f.Actor, Entity: f.Entity, Off: off, Lim: lim,
	})
	if err != nil {
		return nil, 0, err
	}
	total, err := q.q.CountInstanceAudit(ctx, sqlcgen.CountInstanceAuditParams{Since: since, Actor: f.Actor, Entity: f.Entity})
	return auditEntries(rows), int(total), err
}

// auditSince is since as a timestamptz, which holds microseconds. A time
// between two microseconds rounds up, so no entry the log shows as earlier
// is kept. pgx would round it down.
func auditSince(since time.Time) pgtype.Timestamptz {
	if since.IsZero() {
		return pgtype.Timestamptz{}
	}
	us := since.Truncate(time.Microsecond)
	if us.Before(since) {
		us = us.Add(time.Microsecond)
	}
	return pgtype.Timestamptz{Time: us, Valid: true}
}

func auditEntries(rows []*sqlcgen.AuditLog) []datastore.AuditEntry {
	entries := make([]datastore.AuditEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, datastore.AuditEntry{
			ID:           strconv.FormatInt(r.ID, 10),
			Tenant:       r.TenantID.String,
			Revision:     uint64(r.Revision), //nolint:gosec // revisions start at zero and only grow
			Actor:        r.Actor,
			Impersonator: r.Impersonator.String,
			Operation:    r.Operation,
			Before:       r.Before,
			After:        r.After,
			CreatedAt:    r.CreatedAt.Time,
		})
	}
	return entries
}
