-- Management reads, the same as datastore/postgres/queries/reads.sql. The
-- store runs them in one transaction per request, so a page and its total
-- agree. Text sorts by byte, as Postgres does with COLLATE "C". Searches use
-- instr, so % and _ match themselves. The store lowers the search's ASCII
-- letters, and lower folds only those in the column, as Postgres does under
-- COLLATE "C".

-- name: TenantRevision :one
SELECT revision FROM access_revision WHERE tenant_id = CAST(@tenant_id AS TEXT);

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
   WHERE b.tenant_id = CAST(@tenant_id AS TEXT) AND b.role_id = CAST(@admin_role_id AS TEXT)
     AND b.kind IS NULL AND b.resource_id IS NULL
     AND (
       -- Any Admin: the binding reaches some active subject.
       (CAST(@type AS TEXT) = '' AND (
          (b.member_type <> 'group' AND EXISTS (
             SELECT 1 FROM subjects s
              WHERE s.tenant_id = b.tenant_id AND s.type = b.member_type AND s.id = b.member_id AND s.active = 1))
          OR (b.member_type = 'group' AND EXISTS (
             SELECT 1 FROM groups g
              WHERE g.tenant_id = b.tenant_id AND g.id = b.member_id AND g.deleted_at IS NULL
                AND ((g.source = 'builtin' AND EXISTS (
                        SELECT 1 FROM subjects s
                         WHERE s.tenant_id = g.tenant_id AND s.type = 'user' AND s.active = 1))
                  OR EXISTS (
                        SELECT 1 FROM group_members m
                         WHERE m.group_id = g.id AND (
                           SELECT s.active FROM subjects s
                            WHERE s.tenant_id = m.tenant_id AND s.type = m.subject_type AND s.id = m.subject_id) = 1))))))
       -- One subject: it is active, and the binding reaches it.
       OR (CAST(@type AS TEXT) <> '' AND EXISTS (
             SELECT 1 FROM subjects s
              WHERE s.tenant_id = b.tenant_id AND s.type = CAST(@type AS TEXT) AND s.id = CAST(@id AS TEXT) AND s.active = 1)
           AND ((b.member_type = CAST(@type AS TEXT) AND b.member_id = CAST(@id AS TEXT))
             OR (b.member_type = 'group' AND EXISTS (
                SELECT 1 FROM groups g
                 WHERE g.tenant_id = b.tenant_id AND g.id = b.member_id AND g.deleted_at IS NULL
                   AND ((g.source = 'builtin' AND CAST(@type AS TEXT) = 'user')
                     OR EXISTS (
                        SELECT 1 FROM group_members m
                         WHERE m.tenant_id = g.tenant_id AND m.group_id = g.id
                           AND m.subject_type = CAST(@type AS TEXT) AND m.subject_id = CAST(@id AS TEXT)))))))
     )
);

-- Built-in roles come first. Their names, admin, creator and viewer, are
-- already in that order. Custom roles carry their permissions from
-- ListRolePermissions in snapshot.sql.
-- name: ListRolesPage :many
SELECT id, name, builtin, description FROM roles
 WHERE tenant_id IS NULL OR tenant_id = CAST(@tenant_id AS TEXT)
 ORDER BY builtin DESC, name, id
 LIMIT @lim OFFSET @off;

-- name: CountRoles :one
SELECT COUNT(*) FROM roles WHERE tenant_id IS NULL OR tenant_id = CAST(@tenant_id AS TEXT);

-- Filters are empty strings when unset. scope is '', 'tenant' or 'resource'.
-- name: ListBindingsPage :many
SELECT b.id, b.role_id, r.name AS role_name, b.member_type, b.member_id, b.kind, b.resource_id, b.created_by, b.created_at
  FROM bindings b JOIN roles r ON r.id = b.role_id
 WHERE b.tenant_id = CAST(@tenant_id AS TEXT)
   AND (CAST(@role AS TEXT) = '' OR r.name = CAST(@role AS TEXT))
   AND (CAST(@member_type AS TEXT) = ''
        OR (b.member_type = CAST(@member_type AS TEXT) AND b.member_id = CAST(@member_id AS TEXT)))
   AND (CAST(@scope AS TEXT) = ''
        OR (CAST(@scope AS TEXT) = 'tenant' AND b.kind IS NULL)
        OR (CAST(@scope AS TEXT) = 'resource' AND b.kind = CAST(@kind AS TEXT) AND b.resource_id = CAST(@resource_id AS TEXT)))
 ORDER BY b.created_at, b.id
 LIMIT @lim OFFSET @off;

-- name: CountBindings :one
SELECT COUNT(*)
  FROM bindings b JOIN roles r ON r.id = b.role_id
 WHERE b.tenant_id = CAST(@tenant_id AS TEXT)
   AND (CAST(@role AS TEXT) = '' OR r.name = CAST(@role AS TEXT))
   AND (CAST(@member_type AS TEXT) = ''
        OR (b.member_type = CAST(@member_type AS TEXT) AND b.member_id = CAST(@member_id AS TEXT)))
   AND (CAST(@scope AS TEXT) = ''
        OR (CAST(@scope AS TEXT) = 'tenant' AND b.kind IS NULL)
        OR (CAST(@scope AS TEXT) = 'resource' AND b.kind = CAST(@kind AS TEXT) AND b.resource_id = CAST(@resource_id AS TEXT)));

-- The built-in group first, then the rest by name. Deleted groups are left out.
-- name: ListGroupsPage :many
SELECT id, name, source, external_id FROM groups
 WHERE tenant_id = CAST(@tenant_id AS TEXT) AND deleted_at IS NULL
   AND (CAST(@search AS TEXT) = '' OR instr(lower(name), CAST(@search AS TEXT)) > 0)
 ORDER BY source <> 'builtin', name, id
 LIMIT @lim OFFSET @off;

-- name: CountGroups :one
SELECT COUNT(*) FROM groups
 WHERE tenant_id = CAST(@tenant_id AS TEXT) AND deleted_at IS NULL
   AND (CAST(@search AS TEXT) = '' OR instr(lower(name), CAST(@search AS TEXT)) > 0);

-- name: ListGroupMembersPage :many
SELECT subject_type, subject_id FROM group_members
 WHERE tenant_id = CAST(@tenant_id AS TEXT) AND group_id = CAST(@group_id AS TEXT)
 ORDER BY subject_type, subject_id
 LIMIT @lim OFFSET @off;

-- name: CountGroupMembers :one
SELECT COUNT(*) FROM group_members
 WHERE tenant_id = CAST(@tenant_id AS TEXT) AND group_id = CAST(@group_id AS TEXT);

-- The built-in group's members: every active user.
-- name: ListActiveUsersPage :many
SELECT id FROM subjects
 WHERE tenant_id = CAST(@tenant_id AS TEXT) AND type = 'user' AND active = 1
 ORDER BY id
 LIMIT @lim OFFSET @off;

-- name: CountActiveUsers :one
SELECT COUNT(*) FROM subjects
 WHERE tenant_id = CAST(@tenant_id AS TEXT) AND type = 'user' AND active = 1;

-- name: ListSubjectsPage :many
SELECT type, id, source, active, display_name, email FROM subjects
 WHERE tenant_id = CAST(@tenant_id AS TEXT)
   AND (CAST(@search AS TEXT) = ''
        OR instr(lower(id), CAST(@search AS TEXT)) > 0
        OR instr(lower(coalesce(display_name, '')), CAST(@search AS TEXT)) > 0
        OR instr(lower(coalesce(email, '')), CAST(@search AS TEXT)) > 0)
 ORDER BY type, id
 LIMIT @lim OFFSET @off;

-- name: CountSubjects :one
SELECT COUNT(*) FROM subjects
 WHERE tenant_id = CAST(@tenant_id AS TEXT)
   AND (CAST(@search AS TEXT) = ''
        OR instr(lower(id), CAST(@search AS TEXT)) > 0
        OR instr(lower(coalesce(display_name, '')), CAST(@search AS TEXT)) > 0
        OR instr(lower(coalesce(email, '')), CAST(@search AS TEXT)) > 0);
