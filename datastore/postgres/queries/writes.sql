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

-- Appends entries in array order. An empty tenant id, impersonator, before
-- or after stores NULL.
-- name: InsertAudits :exec
INSERT INTO audit_log (tenant_id, revision, actor, impersonator, operation, before, after)
SELECT NULLIF(t.tenant_id, ''), t.revision, t.actor, NULLIF(t.impersonator, ''), t.operation,
       NULLIF(t.before, '')::jsonb, NULLIF(t.after, '')::jsonb
  FROM (SELECT unnest(@tenant_ids::text[]) AS tenant_id, unnest(@revisions::bigint[]) AS revision,
               unnest(@actors::text[]) AS actor, unnest(@impersonators::text[]) AS impersonator,
               unnest(@operations::text[]) AS operation, unnest(@befores::text[]) AS before,
               unnest(@afters::text[]) AS after) AS t;

-- NOTIFY is delivered only when the transaction commits.
-- name: Notify :exec
SELECT pg_notify('latchkey', @payload::text);

-- name: GetDomain :one
SELECT * FROM domains WHERE name = @name;

-- name: UpsertDomainOwner :exec
INSERT INTO domains (name, owner_type, owner_id) VALUES (@name, @owner_type, @owner_id)
ON CONFLICT (name) DO UPDATE SET owner_type = excluded.owner_type, owner_id = excluded.owner_id;

-- name: DomainWithDBRole :one
SELECT name FROM domains WHERE db_role = @db_role::text;

-- name: SetDomainDBRole :exec
UPDATE domains SET db_role = sqlc.narg('db_role')::text WHERE name = @name;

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

-- name: SetSubjectDetails :exec
UPDATE subjects SET display_name = sqlc.narg('display_name')::text, email = sqlc.narg('email')::text
 WHERE tenant_id = @tenant_id::text AND type = @type AND id = @id;

-- Directory sync. Each statement takes any number of rows as arrays. A
-- directory group is found by external_id, deleted or not.
-- name: DirectorySubjects :many
SELECT * FROM subjects
 WHERE tenant_id = @tenant_id::text
   AND (type, id) IN (SELECT unnest(@subject_types::text[]), unnest(@subject_ids::text[]));

-- name: DirectoryGroups :many
SELECT * FROM groups
 WHERE tenant_id = @tenant_id::text AND source = 'directory' AND external_id = ANY(@external_ids::text[]);

-- name: Memberships :many
SELECT group_id, subject_type, subject_id FROM group_members
 WHERE tenant_id = @tenant_id::text
   AND (group_id, subject_type, subject_id) IN
       (SELECT t.group_id::uuid, t.subject_type, t.subject_id
          FROM (SELECT unnest(@group_ids::text[]) AS group_id, unnest(@subject_types::text[]) AS subject_type,
                       unnest(@subject_ids::text[]) AS subject_id) AS t);

-- Sets source to 'directory' whatever it was. An empty name or email stores
-- NULL.
-- name: PutDirectorySubjects :exec
INSERT INTO subjects (tenant_id, type, id, source, active, source_version, display_name, email)
SELECT @tenant_id::text, t.type, t.id, 'directory', t.active, t.source_version,
       NULLIF(t.display_name, ''), NULLIF(t.email, '')
  FROM (SELECT unnest(@types::text[]) AS type, unnest(@ids::text[]) AS id, unnest(@actives::bool[]) AS active,
               unnest(@source_versions::bigint[]) AS source_version,
               unnest(@display_names::text[]) AS display_name, unnest(@emails::text[]) AS email) AS t
ON CONFLICT (tenant_id, type, id) DO UPDATE SET source = excluded.source, active = excluded.active,
  source_version = excluded.source_version, display_name = excluded.display_name, email = excluded.email;

-- A restored group clears deleted_at. A deleted group gets the time of the
-- write, unless its id is in keep_ids, which keeps the stored time.
-- name: PutDirectoryGroups :exec
INSERT INTO groups (tenant_id, id, name, source, external_id, source_version, deleted_at)
SELECT @tenant_id::text, t.id::uuid, t.name, 'directory', t.external_id, t.source_version,
       CASE WHEN t.deleted THEN now() END
  FROM (SELECT unnest(@ids::text[]) AS id, unnest(@names::text[]) AS name,
               unnest(@external_ids::text[]) AS external_id, unnest(@source_versions::bigint[]) AS source_version,
               unnest(@deleted::bool[]) AS deleted) AS t
ON CONFLICT (id) DO UPDATE SET name = excluded.name, source_version = excluded.source_version,
  deleted_at = CASE WHEN excluded.deleted_at IS NOT NULL AND groups.id::text = ANY(@keep_ids::text[])
                    THEN groups.deleted_at ELSE excluded.deleted_at END
 WHERE groups.tenant_id = excluded.tenant_id AND groups.source = 'directory';

-- name: ClearGroupMembers :exec
DELETE FROM group_members
 WHERE tenant_id = @tenant_id::text
   AND group_id IN (SELECT t.id::uuid FROM (SELECT unnest(@group_ids::text[]) AS id) AS t);

-- name: GroupMembers :many
SELECT subject_type, subject_id FROM group_members
 WHERE tenant_id = @tenant_id::text AND group_id = @group_id::uuid
 ORDER BY subject_type, subject_id;

-- name: AddMembers :exec
INSERT INTO group_members (tenant_id, group_id, subject_type, subject_id)
SELECT @tenant_id::text, t.group_id::uuid, t.subject_type, t.subject_id
  FROM (SELECT unnest(@group_ids::text[]) AS group_id, unnest(@subject_types::text[]) AS subject_type,
               unnest(@subject_ids::text[]) AS subject_id) AS t
ON CONFLICT DO NOTHING;

-- name: RemoveMembers :exec
DELETE FROM group_members
 WHERE tenant_id = @tenant_id::text
   AND (group_id, subject_type, subject_id) IN
       (SELECT t.group_id::uuid, t.subject_type, t.subject_id
          FROM (SELECT unnest(@group_ids::text[]) AS group_id, unnest(@subject_types::text[]) AS subject_type,
                       unnest(@subject_ids::text[]) AS subject_id) AS t);
