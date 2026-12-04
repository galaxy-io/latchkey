-- Write queries behind datastore/internal/write, the same as
-- datastore/postgres/queries/writes.sql in SQLite's types. The store has
-- one connection, so its write transaction already runs alone and needs no
-- row locks.

-- name: LockTenant :one
SELECT revision FROM access_revision WHERE tenant_id = @tenant_id;

-- name: BumpTenant :one
UPDATE access_revision SET revision = revision + 1 WHERE tenant_id = @tenant_id RETURNING revision;

-- name: InsertTenant :execrows
INSERT INTO access_revision (tenant_id) VALUES (@tenant_id) ON CONFLICT DO NOTHING;

-- name: LockInstance :one
SELECT revision FROM instance_revision;

-- name: BumpInstance :one
UPDATE instance_revision SET revision = revision + 1 RETURNING revision;

-- name: InsertAudit :exec
INSERT INTO audit_log (tenant_id, revision, actor, impersonator, operation, before, after)
VALUES (sqlc.narg('tenant_id'), @revision, @actor, sqlc.narg('impersonator'), @operation,
        sqlc.narg('before'), sqlc.narg('after'));

-- name: GetDomain :one
SELECT * FROM domains WHERE name = @name;

-- name: UpsertDomainOwner :exec
INSERT INTO domains (name, owner_type, owner_id) VALUES (@name, @owner_type, @owner_id)
ON CONFLICT (name) DO UPDATE SET owner_type = excluded.owner_type, owner_id = excluded.owner_id;

-- name: DomainWithDBRole :one
SELECT name FROM domains WHERE db_role = @db_role;

-- name: SetDomainDBRole :exec
UPDATE domains SET db_role = sqlc.narg('db_role') WHERE name = @name;

-- name: SetDomainVersion :exec
UPDATE domains SET newest_version = CAST(@version AS TEXT) WHERE name = @name;

-- name: SetDomainDisplay :exec
UPDATE domains SET display_name = sqlc.narg('display_name'), logo_url = sqlc.narg('logo_url')
 WHERE name = @name;

-- name: GetKind :one
SELECT * FROM kinds WHERE name = @name;

-- Actions are a JSON array; booleans are 0 or 1.
-- name: UpsertKind :exec
INSERT INTO kinds (name, domain, actions, admin_only, resource_scoped, parent_kind, display_name)
VALUES (@name, @domain, @actions, @admin_only, @resource_scoped, sqlc.narg('parent_kind'),
        sqlc.narg('display_name'))
ON CONFLICT (name) DO UPDATE SET actions = excluded.actions, admin_only = excluded.admin_only,
  resource_scoped = excluded.resource_scoped, parent_kind = excluded.parent_kind,
  display_name = excluded.display_name;

-- name: RetireKind :exec
UPDATE kinds SET retired_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE name = @name;

-- name: RestoreKind :exec
UPDATE kinds SET retired_at = NULL WHERE name = @name;

-- Only exact kind names: a wildcard role depends on no one kind.
-- name: ActionInUse :one
SELECT CAST(EXISTS (SELECT 1 FROM role_permissions WHERE kind_pattern = @kind AND action = @action) AS INTEGER);

-- name: KindHasBindings :one
SELECT CAST(EXISTS (SELECT 1 FROM bindings WHERE kind = CAST(@kind AS TEXT)) AS INTEGER);

-- name: KindInUse :one
SELECT CAST(EXISTS (SELECT 1 FROM bindings WHERE kind = CAST(@kind AS TEXT))
         OR EXISTS (SELECT 1 FROM role_permissions WHERE kind_pattern = CAST(@kind AS TEXT)) AS INTEGER);

-- name: GetRole :one
SELECT * FROM roles WHERE name = @name AND (tenant_id = CAST(@tenant_id AS TEXT) OR tenant_id IS NULL);

-- name: GetRolePermissions :many
SELECT * FROM role_permissions WHERE role_id = @role_id ORDER BY kind_pattern, action;

-- name: InsertRole :exec
INSERT INTO roles (id, tenant_id, name, builtin, description, created_by)
VALUES (@id, CAST(@tenant_id AS TEXT), @name, 0, CAST(@description AS TEXT), CAST(@created_by AS TEXT));

-- name: UpdateRoleDescription :execrows
UPDATE roles SET description = CAST(@description AS TEXT) WHERE tenant_id = CAST(@tenant_id AS TEXT) AND id = @id;

-- name: DeleteRolePermissions :exec
DELETE FROM role_permissions WHERE role_id = @role_id;

-- name: InsertRolePermission :exec
INSERT INTO role_permissions (role_id, kind_pattern, action) VALUES (@role_id, @kind_pattern, @action);

-- name: DeleteRole :execrows
DELETE FROM roles WHERE tenant_id = CAST(@tenant_id AS TEXT) AND id = @id;

-- name: RoleHasBindings :one
SELECT CAST(EXISTS (SELECT 1 FROM bindings WHERE tenant_id = @tenant_id AND role_id = @role_id) AS INTEGER);

-- name: FindBinding :one
SELECT * FROM bindings
 WHERE tenant_id = @tenant_id AND role_id = @role_id
   AND member_type = @member_type AND member_id = @member_id
   AND kind IS sqlc.narg('kind') AND resource_id IS sqlc.narg('resource_id');

-- name: InsertBinding :one
INSERT INTO bindings (tenant_id, id, role_id, member_type, member_id, kind, resource_id, created_by)
VALUES (@tenant_id, @id, @role_id, @member_type, @member_id, sqlc.narg('kind'), sqlc.narg('resource_id'), @created_by)
RETURNING *;

-- name: DeleteBinding :one
DELETE FROM bindings WHERE tenant_id = @tenant_id AND id = @id RETURNING *;

-- name: PurgeResource :execrows
DELETE FROM bindings
 WHERE tenant_id = @tenant_id AND kind = CAST(@kind AS TEXT) AND resource_id = CAST(@resource_id AS TEXT);

-- A deleted directory group is not found.
-- name: GetGroup :one
SELECT * FROM groups
 WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: ManualGroupNamed :one
SELECT CAST(EXISTS (SELECT 1 FROM groups
                     WHERE tenant_id = @tenant_id AND source = 'manual' AND name = @name) AS INTEGER);

-- name: InsertGroup :exec
INSERT INTO groups (tenant_id, id, name, source) VALUES (@tenant_id, @id, @name, @source);

-- name: RenameGroup :exec
UPDATE groups SET name = @name WHERE tenant_id = @tenant_id AND id = @id;

-- Memberships go with the group (ON DELETE CASCADE).
-- name: DeleteGroup :exec
DELETE FROM groups WHERE tenant_id = @tenant_id AND id = @id;

-- name: GroupHasBindings :one
SELECT CAST(EXISTS (SELECT 1 FROM bindings
                     WHERE tenant_id = @tenant_id AND member_type = 'group' AND member_id = @member_id) AS INTEGER);

-- name: AddMember :execrows
INSERT INTO group_members (tenant_id, group_id, subject_type, subject_id)
VALUES (@tenant_id, @group_id, @subject_type, @subject_id) ON CONFLICT DO NOTHING;

-- name: RemoveMember :execrows
DELETE FROM group_members
 WHERE tenant_id = @tenant_id AND group_id = @group_id AND subject_type = @subject_type AND subject_id = @subject_id;

-- name: GetSubject :one
SELECT * FROM subjects WHERE tenant_id = @tenant_id AND type = @type AND id = @id;

-- name: InsertSubject :execrows
INSERT INTO subjects (tenant_id, type, id, source, active, display_name, email)
VALUES (@tenant_id, @type, @id, @source, @active, sqlc.narg('display_name'), sqlc.narg('email'))
ON CONFLICT DO NOTHING;

-- name: SetSubjectActive :exec
UPDATE subjects SET active = @active WHERE tenant_id = @tenant_id AND type = @type AND id = @id;

-- name: SetSubjectDetails :exec
UPDATE subjects SET display_name = sqlc.narg('display_name'), email = sqlc.narg('email')
 WHERE tenant_id = @tenant_id AND type = @type AND id = @id;

-- Directory sync. A directory group is found by external_id, deleted or not.
-- name: GetDirectoryGroup :one
SELECT * FROM groups
 WHERE tenant_id = @tenant_id AND source = 'directory' AND external_id = CAST(@external_id AS TEXT);

-- Inserts or updates a group by id. A restored group clears deleted_at, and
-- a deleted one gets the time of the write. A group that stays deleted goes
-- through UpdateDeletedGroup instead, which keeps it.
-- name: PutDirectoryGroup :exec
INSERT INTO groups (tenant_id, id, name, source, external_id, source_version, deleted_at)
VALUES (@tenant_id, @id, @name, 'directory', CAST(@external_id AS TEXT), CAST(@source_version AS INTEGER),
        CASE WHEN CAST(@deleted AS INTEGER) THEN strftime('%Y-%m-%dT%H:%M:%fZ', 'now') END)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, source_version = excluded.source_version,
  deleted_at = excluded.deleted_at
 WHERE groups.tenant_id = excluded.tenant_id AND groups.source = 'directory';

-- Sets the name and version of a group that stays deleted, keeping when it
-- was deleted.
-- name: UpdateDeletedGroup :exec
UPDATE groups SET name = @name, source_version = CAST(@source_version AS INTEGER)
 WHERE tenant_id = @tenant_id AND id = @id AND source = 'directory';

-- name: MemberExists :one
SELECT CAST(EXISTS (SELECT 1 FROM group_members
                     WHERE tenant_id = @tenant_id AND group_id = @group_id
                       AND subject_type = @subject_type AND subject_id = @subject_id) AS INTEGER);

-- name: DeleteGroupMembers :exec
DELETE FROM group_members WHERE tenant_id = @tenant_id AND group_id = @group_id;

-- name: GroupMembers :many
SELECT subject_type, subject_id FROM group_members
 WHERE tenant_id = @tenant_id AND group_id = @group_id
 ORDER BY subject_type, subject_id;

-- Sets source to 'directory' whatever it was.
-- name: UpsertDirectorySubject :exec
INSERT INTO subjects (tenant_id, type, id, source, active, source_version, display_name, email)
VALUES (@tenant_id, @type, @id, 'directory', @active, CAST(@source_version AS INTEGER),
        sqlc.narg('display_name'), sqlc.narg('email'))
ON CONFLICT (tenant_id, type, id) DO UPDATE SET source = excluded.source, active = excluded.active,
  source_version = excluded.source_version, display_name = excluded.display_name, email = excluded.email;
