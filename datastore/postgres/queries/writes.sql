-- Write queries behind datastore/internal/write. The rules live there; these
-- only read and change rows, inside the store's write transaction.

-- name: LockTenant :one
SELECT revision FROM access_revision WHERE tenant_id = @tenant_id::text FOR UPDATE;

-- name: BumpTenant :one
UPDATE access_revision SET revision = revision + 1 WHERE tenant_id = @tenant_id::text RETURNING revision;

-- name: InsertTenant :execrows
INSERT INTO access_revision (tenant_id) VALUES (@tenant_id::text) ON CONFLICT DO NOTHING;

-- name: LockInstance :one
SELECT revision FROM instance_revision FOR UPDATE;

-- name: BumpInstance :one
UPDATE instance_revision SET revision = revision + 1 RETURNING revision;

-- name: InsertAudit :exec
INSERT INTO audit_log (tenant_id, revision, actor, impersonator, operation, before, after)
VALUES (sqlc.narg('tenant_id')::text, @revision, @actor, sqlc.narg('impersonator')::text, @operation,
        sqlc.narg('before')::jsonb, sqlc.narg('after')::jsonb);

-- NOTIFY is delivered only when the transaction commits.
-- name: Notify :exec
SELECT pg_notify('latchkey', @payload::text);

-- name: GetDomain :one
SELECT * FROM domains WHERE name = @name;

-- name: UpsertDomainOwner :exec
INSERT INTO domains (name, owner_type, owner_id) VALUES (@name, @owner_type, @owner_id)
ON CONFLICT (name) DO UPDATE SET owner_type = excluded.owner_type, owner_id = excluded.owner_id;

-- name: SetDomainVersion :exec
UPDATE domains SET newest_version = @version::text WHERE name = @name;

-- name: SetDomainDisplay :exec
UPDATE domains SET display_name = sqlc.narg('display_name')::text, logo_url = sqlc.narg('logo_url')::text
 WHERE name = @name;

-- name: GetKind :one
SELECT * FROM kinds WHERE name = @name;

-- name: UpsertKind :exec
INSERT INTO kinds (name, domain, actions, admin_only, resource_scoped, parent_kind, display_name)
VALUES (@name, @domain, @actions::text[], @admin_only, @resource_scoped, sqlc.narg('parent_kind')::text,
        sqlc.narg('display_name')::text)
ON CONFLICT (name) DO UPDATE SET actions = excluded.actions, admin_only = excluded.admin_only,
  resource_scoped = excluded.resource_scoped, parent_kind = excluded.parent_kind,
  display_name = excluded.display_name;

-- name: RetireKind :exec
UPDATE kinds SET retired_at = now() WHERE name = @name;

-- name: RestoreKind :exec
UPDATE kinds SET retired_at = NULL WHERE name = @name;

-- Only exact kind names: a wildcard role depends on no one kind.
-- name: ActionInUse :one
SELECT (EXISTS (SELECT 1 FROM role_permissions WHERE kind_pattern = @kind::text AND action = @action))::bool;

-- name: KindHasBindings :one
SELECT (EXISTS (SELECT 1 FROM bindings WHERE kind = @kind::text))::bool;

-- name: KindInUse :one
SELECT (EXISTS (SELECT 1 FROM bindings WHERE kind = @kind::text)
     OR EXISTS (SELECT 1 FROM role_permissions WHERE kind_pattern = @kind::text))::bool;

-- name: GetRole :one
SELECT * FROM roles WHERE name = @name AND (tenant_id = @tenant_id::text OR tenant_id IS NULL);

-- name: GetRolePermissions :many
SELECT * FROM role_permissions WHERE role_id = @role_id::uuid ORDER BY kind_pattern, action;

-- name: InsertRole :exec
INSERT INTO roles (id, tenant_id, name, builtin, description, created_by)
VALUES (@id::uuid, @tenant_id::text, @name, false, @description::text, @created_by::text);

-- name: UpdateRoleDescription :execrows
UPDATE roles SET description = @description::text WHERE tenant_id = @tenant_id::text AND id = @id::uuid;

-- name: DeleteRolePermissions :exec
DELETE FROM role_permissions WHERE role_id = @role_id::uuid;

-- name: InsertRolePermission :exec
INSERT INTO role_permissions (role_id, kind_pattern, action) VALUES (@role_id::uuid, @kind_pattern, @action);

-- name: DeleteRole :execrows
DELETE FROM roles WHERE tenant_id = @tenant_id::text AND id = @id::uuid;

-- name: RoleHasBindings :one
SELECT (EXISTS (SELECT 1 FROM bindings WHERE tenant_id = @tenant_id::text AND role_id = @role_id::uuid))::bool;

-- name: FindBinding :one
SELECT * FROM bindings
 WHERE tenant_id = @tenant_id::text AND role_id = @role_id::uuid
   AND member_type = @member_type AND member_id = @member_id
   AND kind IS NOT DISTINCT FROM sqlc.narg('kind')::text
   AND resource_id IS NOT DISTINCT FROM sqlc.narg('resource_id')::text;

-- name: InsertBinding :one
INSERT INTO bindings (tenant_id, id, role_id, member_type, member_id, kind, resource_id, created_by)
VALUES (@tenant_id::text, @id::uuid, @role_id::uuid, @member_type, @member_id,
        sqlc.narg('kind')::text, sqlc.narg('resource_id')::text, @created_by)
RETURNING *;

-- name: DeleteBinding :one
DELETE FROM bindings WHERE tenant_id = @tenant_id::text AND id = @id::uuid RETURNING *;

-- name: PurgeResource :execrows
DELETE FROM bindings WHERE tenant_id = @tenant_id::text AND kind = @kind::text AND resource_id = @resource_id::text;

-- A deleted directory group is not found.
-- name: GetGroup :one
SELECT * FROM groups
 WHERE tenant_id = @tenant_id::text AND id = @id::uuid AND deleted_at IS NULL;

-- name: ManualGroupNamed :one
SELECT (EXISTS (SELECT 1 FROM groups
                 WHERE tenant_id = @tenant_id::text AND source = 'manual' AND name = @name))::bool;

-- name: InsertGroup :exec
INSERT INTO groups (tenant_id, id, name, source) VALUES (@tenant_id::text, @id::uuid, @name, @source);

-- name: RenameGroup :exec
UPDATE groups SET name = @name WHERE tenant_id = @tenant_id::text AND id = @id::uuid;

-- Memberships go with the group (ON DELETE CASCADE).
-- name: DeleteGroup :exec
DELETE FROM groups WHERE tenant_id = @tenant_id::text AND id = @id::uuid;

-- name: GroupHasBindings :one
SELECT (EXISTS (SELECT 1 FROM bindings
                 WHERE tenant_id = @tenant_id::text AND member_type = 'group' AND member_id = @member_id))::bool;

-- name: AddMember :execrows
INSERT INTO group_members (tenant_id, group_id, subject_type, subject_id)
VALUES (@tenant_id::text, @group_id::uuid, @subject_type, @subject_id) ON CONFLICT DO NOTHING;

-- name: RemoveMember :execrows
DELETE FROM group_members
 WHERE tenant_id = @tenant_id::text AND group_id = @group_id::uuid
   AND subject_type = @subject_type AND subject_id = @subject_id;

-- name: GetSubject :one
SELECT * FROM subjects WHERE tenant_id = @tenant_id::text AND type = @type AND id = @id;

-- name: InsertSubject :execrows
INSERT INTO subjects (tenant_id, type, id, source, active, display_name, email)
VALUES (@tenant_id::text, @type, @id, @source, @active,
        sqlc.narg('display_name')::text, sqlc.narg('email')::text)
ON CONFLICT DO NOTHING;

-- name: SetSubjectActive :exec
UPDATE subjects SET active = @active WHERE tenant_id = @tenant_id::text AND type = @type AND id = @id;

-- Directory sync. A subject or group it writes carries the version of the
-- newest directory change applied to it.

-- name: SaveDirectorySubject :exec
INSERT INTO subjects (tenant_id, type, id, source, active, display_name, email, source_version)
VALUES (@tenant_id::text, @type, @id, 'directory', @active,
        sqlc.narg('display_name')::text, sqlc.narg('email')::text, @source_version::bigint)
ON CONFLICT (tenant_id, type, id) DO UPDATE SET source = excluded.source, active = excluded.active,
  display_name = excluded.display_name, email = excluded.email, source_version = excluded.source_version;

-- Deleted groups too: a recreated directory group keeps its id, and so its
-- bindings.
-- name: GetDirectoryGroup :one
SELECT * FROM groups WHERE tenant_id = @tenant_id::text AND external_id = @external_id::text;

-- name: DirectoryGroupNamed :one
SELECT (EXISTS (SELECT 1 FROM groups
                 WHERE tenant_id = @tenant_id::text AND source = 'directory' AND name = @name))::bool;

-- name: InsertDirectoryGroup :exec
INSERT INTO groups (tenant_id, id, name, source, external_id, source_version)
VALUES (@tenant_id::text, @id::uuid, @name, 'directory', @external_id::text, @source_version::bigint);

-- A group deleted again keeps the time it was first deleted.
-- name: UpdateDirectoryGroup :exec
UPDATE groups SET name = @name, source_version = @source_version::bigint,
       deleted_at = CASE WHEN @deleted::bool THEN coalesce(deleted_at, now()) END
 WHERE tenant_id = @tenant_id::text AND id = @id::uuid;

-- name: ListMembers :many
SELECT subject_type, subject_id FROM group_members
 WHERE tenant_id = @tenant_id::text AND group_id = @group_id::uuid
 ORDER BY subject_type, subject_id;

-- name: ClearMembers :exec
DELETE FROM group_members WHERE tenant_id = @tenant_id::text AND group_id = @group_id::uuid;
