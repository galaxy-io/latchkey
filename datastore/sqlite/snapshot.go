package sqlite

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/datastore/sqlite/sqlcgen"
	"github.com/galaxy-io/latchkey/engine"
)

// allTenants is the tenant filter that reads every tenant.
const allTenants = ""

// LoadSnapshot reads the kinds and every provisioned tenant in one
// transaction.
func (s *Store) LoadSnapshot(ctx context.Context) (*engine.Snapshot, error) {
	var snap *engine.Snapshot
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
		kinds, rev, err := loadKinds(ctx, q)
		if err != nil {
			return err
		}
		tenants, err := loadTenants(ctx, q, allTenants)
		if err != nil {
			return err
		}
		snap = &engine.Snapshot{Kinds: kinds, Tenants: tenants, InstanceRevision: rev}
		return nil
	})
	return snap, err
}

// LoadTenant reads one tenant in one transaction.
func (s *Store) LoadTenant(ctx context.Context, id string) (*engine.Tenant, error) {
	// A valid id is never empty, so this also keeps id from meaning
	// allTenants.
	if !datastore.ValidTenantID(id) {
		return nil, fmt.Errorf("%w: %q", datastore.ErrTenantNotProvisioned, id)
	}
	var tenant *engine.Tenant
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
		tenants, err := loadTenants(ctx, q, id)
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

// read runs fn in one transaction. The store has a single connection, so
// no write can land between its queries.
func (s *Store) read(ctx context.Context, fn func(q *sqlcgen.Queries) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("datastore/sqlite: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(sqlcgen.New(tx)); err != nil {
		return fmt.Errorf("datastore/sqlite: read: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("datastore/sqlite: commit: %w", err)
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
		var actions []string
		if err := json.Unmarshal([]byte(r.Actions), &actions); err != nil {
			return nil, 0, fmt.Errorf("kind %s actions: %w", r.Name, err)
		}
		kinds[r.Name] = policy.Kind(r.Name, actions, r.AdminOnly != 0, r.ResourceScoped != 0, r.ParentKind.String, r.DisplayName.String, r.RetiredAt.Valid)
	}
	return kinds, policy.Revision(rev), nil
}

// loadTenants reads every provisioned tenant, or one when tenant is set.
func loadTenants(ctx context.Context, q *sqlcgen.Queries, tenant string) (map[string]*engine.Tenant, error) {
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
		b.Subject(r.TenantID, r.Type, r.ID, r.Active != 0, r.Source, r.DisplayName.String, r.Email.String)
	}
	groups, err := q.ListGroups(ctx, tenant)
	if err != nil {
		return nil, err
	}
	for _, r := range groups {
		b.Group(r.TenantID, r.ID, r.Name, r.Source, r.ExternalID.String)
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
		b.Role(r.TenantID.String, r.ID, r.Name, r.Description.String)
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
		created, err := parseTime(r.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("binding %s created_at: %w", r.ID, err)
		}
		b.Binding(r.TenantID, r.ID, r.RoleID, r.MemberType, r.MemberID, r.Kind.String, r.ResourceID.String, r.CreatedBy, created)
	}
	return b.Tenants, nil
}
