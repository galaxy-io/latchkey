-- Audit reads, the same as datastore/sqlite/queries/audit.sql. A tenant's
-- log and the instance's are separate queries, so each filters on
-- tenant_id alone and walks the (tenant_id, created_at) index newest first.
-- Unset filters are empty strings, and an unset since is NULL. The entity is
-- the operation up to its first dot, or the whole operation when it has none.

-- Newest first. Entries one transaction wrote share created_at, the
-- transaction's start, so the id breaks the tie, the newest written first.
-- name: ListTenantAuditPage :many
SELECT id, tenant_id, revision, actor, impersonator, operation, before, after, created_at FROM audit_log
 WHERE tenant_id = @tenant_id::text
   AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
   AND (@actor::text = '' OR actor = @actor::text)
   AND (@entity::text = '' OR split_part(operation, '.', 1) = @entity::text)
 ORDER BY created_at DESC, id DESC
 LIMIT @lim::int OFFSET @off::int;

-- name: CountTenantAudit :one
SELECT COUNT(*) FROM audit_log
 WHERE tenant_id = @tenant_id::text
   AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
   AND (@actor::text = '' OR actor = @actor::text)
   AND (@entity::text = '' OR split_part(operation, '.', 1) = @entity::text);

-- name: ListInstanceAuditPage :many
SELECT id, tenant_id, revision, actor, impersonator, operation, before, after, created_at FROM audit_log
 WHERE tenant_id IS NULL
   AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
   AND (@actor::text = '' OR actor = @actor::text)
   AND (@entity::text = '' OR split_part(operation, '.', 1) = @entity::text)
 ORDER BY created_at DESC, id DESC
 LIMIT @lim::int OFFSET @off::int;

-- name: CountInstanceAudit :one
SELECT COUNT(*) FROM audit_log
 WHERE tenant_id IS NULL
   AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
   AND (@actor::text = '' OR actor = @actor::text)
   AND (@entity::text = '' OR split_part(operation, '.', 1) = @entity::text);
