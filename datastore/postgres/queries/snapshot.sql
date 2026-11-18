-- Snapshot reads. Each list takes an optional tenant: NULL reads every
-- tenant for a full load, a tenant id reads one for a reload. The store runs
-- them in one REPEATABLE READ transaction so the revisions match the rows.

-- name: InstanceRevision :one
SELECT revision FROM instance_revision;

-- name: ListKinds :many
SELECT name, actions, admin_only, resource_scoped, parent_kind, display_name,
       (retired_at IS NOT NULL)::bool AS retired
  FROM kinds;

-- name: ListTenantRevisions :many
SELECT tenant_id, revision FROM access_revision
 WHERE sqlc.narg('tenant_id')::text IS NULL OR tenant_id = sqlc.narg('tenant_id');

-- name: ListSubjects :many
SELECT tenant_id, type, id, active, source, display_name, email FROM subjects
 WHERE sqlc.narg('tenant_id')::text IS NULL OR tenant_id = sqlc.narg('tenant_id');

-- Directory groups are soft deleted. A deleted group grants nothing, but its
-- bindings stay so a recreated group gets them back.
-- name: ListGroups :many
SELECT tenant_id, id, name, source, external_id FROM groups
 WHERE deleted_at IS NULL
   AND (sqlc.narg('tenant_id')::text IS NULL OR tenant_id = sqlc.narg('tenant_id'));

-- name: ListGroupMembers :many
SELECT m.tenant_id, m.group_id, m.subject_type, m.subject_id
  FROM group_members m JOIN groups g ON g.id = m.group_id
 WHERE g.deleted_at IS NULL
   AND (sqlc.narg('tenant_id')::text IS NULL OR m.tenant_id = sqlc.narg('tenant_id'))
 ORDER BY m.group_id, m.subject_type, m.subject_id;

-- Built-in roles are computed by the engine, so only custom roles load.
-- name: ListCustomRoles :many
SELECT tenant_id, id, name, description FROM roles
 WHERE NOT builtin
   AND (sqlc.narg('tenant_id')::text IS NULL OR tenant_id = sqlc.narg('tenant_id'));

-- name: ListRolePermissions :many
SELECT r.id AS role_id, p.kind_pattern, p.action
  FROM role_permissions p JOIN roles r ON r.id = p.role_id
 WHERE sqlc.narg('tenant_id')::text IS NULL OR r.tenant_id = sqlc.narg('tenant_id')
 ORDER BY p.role_id, p.kind_pattern, p.action;

-- Ordered so the engine reports the same granting binding on every replica.
-- name: ListBindings :many
SELECT tenant_id, id, role_id, member_type, member_id, kind, resource_id, created_by, created_at FROM bindings
 WHERE sqlc.narg('tenant_id')::text IS NULL OR tenant_id = sqlc.narg('tenant_id')
 ORDER BY created_at, id;

-- name: Revisions :many
SELECT tenant_id, revision FROM access_revision
 WHERE tenant_id = ANY(sqlc.arg('tenant_ids')::text[]);
