-- Audit log reads, for AuditService. An empty tenant id selects the
-- instance-level entries, whose tenant_id is NULL. A valid tenant id is
-- never empty, so the two cannot be confused.

-- name: CountAudit :one
SELECT count(*) FROM audit_log
 WHERE (tenant_id = @tenant_id::text OR (@tenant_id::text = '' AND tenant_id IS NULL))
   AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
   AND (@actor::text = '' OR actor = @actor::text)
   AND (@entity::text = '' OR split_part(operation, '.', 1) = @entity::text);

-- Newest first. Entries written in one transaction share created_at, so the
-- id breaks the tie in the order they were written.
-- name: ListAudit :many
SELECT id, tenant_id, revision, actor, impersonator, operation, before, after, created_at FROM audit_log
 WHERE (tenant_id = @tenant_id::text OR (@tenant_id::text = '' AND tenant_id IS NULL))
   AND (sqlc.narg('since')::timestamptz IS NULL OR created_at >= sqlc.narg('since')::timestamptz)
   AND (@actor::text = '' OR actor = @actor::text)
   AND (@entity::text = '' OR split_part(operation, '.', 1) = @entity::text)
 ORDER BY created_at DESC, id DESC
 LIMIT @row_limit::bigint OFFSET @row_offset::bigint;
