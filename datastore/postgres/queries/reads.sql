-- Management reads, the same as datastore/sqlite/queries/reads.sql. The
-- store runs them in one read-only REPEATABLE READ transaction per request,
-- so a page and its total agree. Text sorts with COLLATE "C", by byte, as
-- SQLite does. Searches use strpos, so % and _ match themselves. The store
-- lowers the search's ASCII letters, and lower over COLLATE "C" folds only
-- those in the column, as SQLite does.

-- name: TenantRevision :one
SELECT revision FROM access_revision WHERE tenant_id = @tenant_id::text;

-- An Admin is a known, active subject with a tenant-scoped Admin binding to
-- itself, to a group it is in that is not deleted, or, for a user, to the
-- built-in group. engine.Snapshot.IsAdmin is the same rule. With a type and
-- id it asks about one subject. With both empty it asks whether the tenant
-- has any Admin, for the last-Admin guard, so the two can never disagree.
-- It starts from the tenant's Admin bindings, usually a handful, found
-- through bindings' unique index on (tenant_id, role_id, ...), and from each
-- reaches subjects only by key: the bound subject, the group by its id, then
-- each member's own row. So it never walks the tenant's subjects, except the
-- Everyone branch looking for an active user, which stops at the first. The
-- two modes are separate branches, each able to use its indexes, and
-- storetest checks both against the same fixtures. Each write runs it under
-- the tenant's lock.
-- name: AdminExists :one
SELECT EXISTS (
  SELECT 1 FROM bindings b
   WHERE b.tenant_id = @tenant_id::text AND b.role_id = @admin_role_id::uuid
     AND b.kind IS NULL AND b.resource_id IS NULL
     AND (
       -- Any Admin: the binding reaches some active subject.
       (@type::text = '' AND (
          (b.member_type <> 'group' AND EXISTS (
             SELECT 1 FROM subjects s
              WHERE s.tenant_id = b.tenant_id AND s.type = b.member_type AND s.id = b.member_id AND s.active))
          OR (b.member_type = 'group' AND EXISTS (
             SELECT 1 FROM groups g
              WHERE g.tenant_id = b.tenant_id AND g.deleted_at IS NULL
                AND g.id = (CASE WHEN b.member_type = 'group' THEN b.member_id END)::uuid AND g.id::text = b.member_id
                AND ((g.source = 'builtin' AND EXISTS (
                        SELECT 1 FROM subjects s
                         WHERE s.tenant_id = g.tenant_id AND s.type = 'user' AND s.active))
                  OR EXISTS (
                        SELECT 1 FROM group_members m
                         WHERE m.group_id = g.id AND (
                           SELECT s.active FROM subjects s
                            WHERE s.tenant_id = m.tenant_id AND s.type = m.subject_type AND s.id = m.subject_id)))))))
       -- One subject: it is active, and the binding reaches it.
       OR (@type::text <> '' AND EXISTS (
             SELECT 1 FROM subjects s
              WHERE s.tenant_id = b.tenant_id AND s.type = @type::text AND s.id = @id::text AND s.active)
           AND ((b.member_type = @type::text AND b.member_id = @id::text)
             OR (b.member_type = 'group' AND EXISTS (
                SELECT 1 FROM groups g
                 WHERE g.tenant_id = b.tenant_id AND g.deleted_at IS NULL
                   AND g.id = (CASE WHEN b.member_type = 'group' THEN b.member_id END)::uuid AND g.id::text = b.member_id
                   AND ((g.source = 'builtin' AND @type::text = 'user')
                     OR EXISTS (
                        SELECT 1 FROM group_members m
                         WHERE m.tenant_id = g.tenant_id AND m.group_id = g.id
                           AND m.subject_type = @type::text AND m.subject_id = @id::text))))))
     )
);

-- Built-in roles come first. Their names, admin, creator and viewer, are
-- already in that order. Custom roles carry their permissions from
-- ListRolePermissions in snapshot.sql.
-- name: ListRolesPage :many
SELECT id, name, builtin, description FROM roles
 WHERE tenant_id IS NULL OR tenant_id = @tenant_id::text
 ORDER BY builtin DESC, name COLLATE "C", id
 LIMIT @lim::int OFFSET @off::int;

-- name: CountRoles :one
SELECT COUNT(*) FROM roles WHERE tenant_id IS NULL OR tenant_id = @tenant_id::text;

-- Filters are empty strings when unset. scope is '', 'tenant' or 'resource'.
-- name: ListBindingsPage :many
SELECT b.id, b.role_id, r.name AS role_name, b.member_type, b.member_id, b.kind, b.resource_id, b.created_by, b.created_at
  FROM bindings b JOIN roles r ON r.id = b.role_id
 WHERE b.tenant_id = @tenant_id::text
   AND (@role::text = '' OR r.name = @role::text)
   AND (@member_type::text = ''
        OR (b.member_type = @member_type::text AND b.member_id = @member_id::text))
   AND (@scope::text = ''
        OR (@scope::text = 'tenant' AND b.kind IS NULL)
        OR (@scope::text = 'resource' AND b.kind = @kind::text AND b.resource_id = @resource_id::text))
 ORDER BY b.created_at, b.id
 LIMIT @lim::int OFFSET @off::int;

-- name: CountBindings :one
SELECT COUNT(*)
  FROM bindings b JOIN roles r ON r.id = b.role_id
 WHERE b.tenant_id = @tenant_id::text
   AND (@role::text = '' OR r.name = @role::text)
   AND (@member_type::text = ''
        OR (b.member_type = @member_type::text AND b.member_id = @member_id::text))
   AND (@scope::text = ''
        OR (@scope::text = 'tenant' AND b.kind IS NULL)
        OR (@scope::text = 'resource' AND b.kind = @kind::text AND b.resource_id = @resource_id::text));

-- The built-in group first, then the rest by name. Deleted groups are left out.
-- name: ListGroupsPage :many
SELECT id, name, source, external_id FROM groups
 WHERE tenant_id = @tenant_id::text AND deleted_at IS NULL
   AND (@search::text = '' OR strpos(lower(name COLLATE "C"), @search::text) > 0)
 ORDER BY source <> 'builtin', name COLLATE "C", id
 LIMIT @lim::int OFFSET @off::int;

-- name: CountGroups :one
SELECT COUNT(*) FROM groups
 WHERE tenant_id = @tenant_id::text AND deleted_at IS NULL
   AND (@search::text = '' OR strpos(lower(name COLLATE "C"), @search::text) > 0);

-- name: ListGroupMembersPage :many
SELECT subject_type, subject_id FROM group_members
 WHERE tenant_id = @tenant_id::text AND group_id = @group_id::uuid
 ORDER BY subject_type COLLATE "C", subject_id COLLATE "C"
 LIMIT @lim::int OFFSET @off::int;

-- name: CountGroupMembers :one
SELECT COUNT(*) FROM group_members
 WHERE tenant_id = @tenant_id::text AND group_id = @group_id::uuid;

-- The built-in group's members: every active user.
-- name: ListActiveUsersPage :many
SELECT id FROM subjects
 WHERE tenant_id = @tenant_id::text AND type = 'user' AND active
 ORDER BY id COLLATE "C"
 LIMIT @lim::int OFFSET @off::int;

-- name: CountActiveUsers :one
SELECT COUNT(*) FROM subjects
 WHERE tenant_id = @tenant_id::text AND type = 'user' AND active;

-- name: ListSubjectsPage :many
SELECT type, id, source, active, display_name, email FROM subjects
 WHERE tenant_id = @tenant_id::text
   AND (@search::text = ''
        OR strpos(lower(id COLLATE "C"), @search::text) > 0
        OR strpos(lower(coalesce(display_name, '') COLLATE "C"), @search::text) > 0
        OR strpos(lower(coalesce(email, '') COLLATE "C"), @search::text) > 0)
 ORDER BY type COLLATE "C", id COLLATE "C"
 LIMIT @lim::int OFFSET @off::int;

-- name: CountSubjects :one
SELECT COUNT(*) FROM subjects
 WHERE tenant_id = @tenant_id::text
   AND (@search::text = ''
        OR strpos(lower(id COLLATE "C"), @search::text) > 0
        OR strpos(lower(coalesce(display_name, '') COLLATE "C"), @search::text) > 0
        OR strpos(lower(coalesce(email, '') COLLATE "C"), @search::text) > 0);
