-- Audit reads, the same as datastore/postgres/queries/audit.sql. A tenant's
-- log and the instance's are separate queries, so each filters on
-- tenant_id alone and walks the (tenant_id, created_at) index newest first.
-- Unset filters are empty strings, and since is in created_at's own format,
-- so comparing the text orders the times. The entity is the operation up to
-- its first dot, or the whole operation when it has none, as Postgres's
-- split_part reads it.

-- Newest first. Entries one transaction wrote can share created_at, so the
-- id breaks the tie, the newest written first.
-- name: ListTenantAuditPage :many
SELECT id, tenant_id, revision, actor, impersonator, operation, before, after, created_at FROM audit_log
 WHERE tenant_id = CAST(@tenant_id AS TEXT)
   AND (CAST(@since AS TEXT) = '' OR created_at >= CAST(@since AS TEXT))
   AND (CAST(@actor AS TEXT) = '' OR actor = CAST(@actor AS TEXT))
   AND (CAST(@entity AS TEXT) = '' OR CASE WHEN instr(operation, '.') = 0 THEN operation ELSE substr(operation, 1, instr(operation, '.') - 1) END = CAST(@entity AS TEXT))
 ORDER BY created_at DESC, id DESC
 LIMIT @lim OFFSET @off;

-- name: CountTenantAudit :one
SELECT COUNT(*) FROM audit_log
 WHERE tenant_id = CAST(@tenant_id AS TEXT)
   AND (CAST(@since AS TEXT) = '' OR created_at >= CAST(@since AS TEXT))
   AND (CAST(@actor AS TEXT) = '' OR actor = CAST(@actor AS TEXT))
   AND (CAST(@entity AS TEXT) = '' OR CASE WHEN instr(operation, '.') = 0 THEN operation ELSE substr(operation, 1, instr(operation, '.') - 1) END = CAST(@entity AS TEXT));

-- name: ListInstanceAuditPage :many
SELECT id, tenant_id, revision, actor, impersonator, operation, before, after, created_at FROM audit_log
 WHERE tenant_id IS NULL
   AND (CAST(@since AS TEXT) = '' OR created_at >= CAST(@since AS TEXT))
   AND (CAST(@actor AS TEXT) = '' OR actor = CAST(@actor AS TEXT))
   AND (CAST(@entity AS TEXT) = '' OR CASE WHEN instr(operation, '.') = 0 THEN operation ELSE substr(operation, 1, instr(operation, '.') - 1) END = CAST(@entity AS TEXT))
 ORDER BY created_at DESC, id DESC
 LIMIT @lim OFFSET @off;

-- name: CountInstanceAudit :one
SELECT COUNT(*) FROM audit_log
 WHERE tenant_id IS NULL
   AND (CAST(@since AS TEXT) = '' OR created_at >= CAST(@since AS TEXT))
   AND (CAST(@actor AS TEXT) = '' OR actor = CAST(@actor AS TEXT))
   AND (CAST(@entity AS TEXT) = '' OR CASE WHEN instr(operation, '.') = 0 THEN operation ELSE substr(operation, 1, instr(operation, '.') - 1) END = CAST(@entity AS TEXT));
