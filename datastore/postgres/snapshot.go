package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/datastore/postgres/sqlcgen"
	"github.com/galaxy-io/latchkey/engine"
)

// LoadSnapshot reads the kinds and every provisioned tenant in one
// consistent transaction.
func (s *Store) LoadSnapshot(ctx context.Context) (*engine.Snapshot, error) {
	var snap *engine.Snapshot
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
		kinds, rev, err := loadKinds(ctx, q)
		if err != nil {
			return err
		}
		tenants, err := loadTenants(ctx, q, pgtype.Text{})
		if err != nil {
			return err
		}
		snap = &engine.Snapshot{Kinds: kinds, Tenants: tenants, InstanceRevision: rev}
		return nil
	})
	return snap, err
}

// LoadTenant reads one tenant in one consistent transaction.
func (s *Store) LoadTenant(ctx context.Context, tenantID string) (*engine.Tenant, error) {
	id, ok := policy.TenantID(tenantID)
	if !ok {
		return nil, fmt.Errorf("%w: %q is not a UUID", datastore.ErrTenantNotProvisioned, tenantID)
	}
	var tenant *engine.Tenant
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
		tenants, err := loadTenants(ctx, q, pgtype.Text{String: id, Valid: true})
		if err != nil {
			return err
		}
		t, ok := tenants[id]
		if !ok {
			return fmt.Errorf("%w: %s", datastore.ErrTenantNotProvisioned, id)
		}
		tenant = t
		return nil
	})
	return tenant, err
}

// LoadKinds reads the shared kinds and the instance revision.
func (s *Store) LoadKinds(ctx context.Context) (map[string]engine.Kind, uint64, error) {
	var (
		kinds map[string]engine.Kind
		rev   uint64
	)
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
		var err error
		kinds, rev, err = loadKinds(ctx, q)
		return err
	})
	return kinds, rev, err
}

// Revisions reads the given tenants' revisions and the instance revision.
func (s *Store) Revisions(ctx context.Context, tenantIDs []string) (datastore.Revisions, error) {
	revs := datastore.Revisions{Tenants: make(map[string]uint64, len(tenantIDs))}
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
		inst, err := q.InstanceRevision(ctx)
		if err != nil {
			return err
		}
		revs.Instance = policy.Revision(inst)
		rows, err := q.Revisions(ctx, policy.TenantIDs(tenantIDs))
		if err != nil {
			return err
		}
		for _, r := range rows {
			revs.Tenants[r.TenantID] = policy.Revision(r.Revision)
		}
		return nil
	})
	return revs, err
}

// read runs fn in a read-only REPEATABLE READ transaction, so every query
// in it sees the same committed state.
func (s *Store) read(ctx context.Context, fn func(q *sqlcgen.Queries) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("datastore/postgres: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(sqlcgen.New(tx)); err != nil {
		return fmt.Errorf("datastore/postgres: read: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("datastore/postgres: commit: %w", err)
	}
	return nil
}

func loadKinds(ctx context.Context, q *sqlcgen.Queries) (map[string]engine.Kind, uint64, error) {
	rev, err := q.InstanceRevision(ctx)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.ListKinds(ctx)
	if err != nil {
		return nil, 0, err
	}
	kinds := make(map[string]engine.Kind, len(rows))
	for _, r := range rows {
		kinds[r.Name] = policy.Kind(r.Name, r.Actions, r.AdminOnly, r.ResourceScoped, r.ParentKind.String, r.Retired)
	}
	return kinds, policy.Revision(rev), nil
}

// loadTenants reads every provisioned tenant, or one when tenant is set.
func loadTenants(ctx context.Context, q *sqlcgen.Queries, tenant pgtype.Text) (map[string]*engine.Tenant, error) {
	b := policy.NewBuilder()
	revs, err := q.ListTenantRevisions(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, r := range revs {
		b.Tenant(r.TenantID, r.Revision)
	}
	subjects, err := q.ListSubjects(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, r := range subjects {
		b.Subject(r.TenantID, r.Type, r.ID, r.Active)
	}
	groups, err := q.ListGroups(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, r := range groups {
		b.Group(r.TenantID, r.ID, r.Name, r.Builtin)
	}
	members, err := q.ListGroupMembers(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, r := range members {
		b.Member(r.TenantID, r.GroupID, r.SubjectType, r.SubjectID)
	}
	roles, err := q.ListCustomRoles(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, r := range roles {
		b.Role(r.TenantID.String, r.ID, r.Name)
	}
	perms, err := q.ListRolePermissions(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, r := range perms {
		b.Permission(r.RoleID, r.KindPattern, r.Action)
	}
	bindings, err := q.ListBindings(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, r := range bindings {
		b.Binding(r.TenantID, r.ID, r.RoleID, r.MemberType, r.MemberID, r.Kind.String, r.ResourceID.String)
	}
	return b.Tenants, nil
}
