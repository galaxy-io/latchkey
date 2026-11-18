-- Audit log reads, the same as datastore/postgres/queries/audit.sql. An
-- empty tenant id selects the instance-level entries, whose tenant_id is
-- NULL, and an empty since, actor or entity filters nothing. Timestamps are text in
-- one fixed format, so they compare as strings.

-- name: CountAudit :one
SELECT count(*) FROM audit_log
 WHERE (tenant_id = CAST(@tenant_id AS TEXT) OR (CAST(@tenant_id AS TEXT) = '' AND tenant_id IS NULL))
   AND (CAST(@since AS TEXT) = '' OR created_at >= CAST(@since AS TEXT))
   AND (CAST(@actor AS TEXT) = '' OR actor = CAST(@actor AS TEXT))
   AND (CAST(@entity AS TEXT) = '' OR substr(operation, 1, instr(operation, '.') - 1) = CAST(@entity AS TEXT));

-- Newest first. Entries written in one transaction can share created_at,
-- so the id breaks the tie in the order they were written.
-- name: ListAudit :many
SELECT id, tenant_id, revision, actor, impersonator, operation, before, after, created_at FROM audit_log
 WHERE (tenant_id = CAST(@tenant_id AS TEXT) OR (CAST(@tenant_id AS TEXT) = '' AND tenant_id IS NULL))
   AND (CAST(@since AS TEXT) = '' OR created_at >= CAST(@since AS TEXT))
   AND (CAST(@actor AS TEXT) = '' OR actor = CAST(@actor AS TEXT))
   AND (CAST(@entity AS TEXT) = '' OR substr(operation, 1, instr(operation, '.') - 1) = CAST(@entity AS TEXT))
 ORDER BY created_at DESC, id DESC
 LIMIT CAST(@row_limit AS INTEGER) OFFSET CAST(@row_offset AS INTEGER);
