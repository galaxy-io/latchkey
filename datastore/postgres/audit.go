package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
)

var _ datastore.AuditMaintainer = (*Store)(nil)

// MaintainAudit creates the audit partitions of this month and the next
// auditMonthsAhead, and of any other month with entries in the default
// partition, and moves those entries into their month. The runtime role
// may call it.
func (s *Store) MaintainAudit(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, "SELECT latchkey.ensure_audit_partitions($1)", auditMonthsAhead); err != nil {
		return fmt.Errorf("datastore/postgres: audit partitions: %w", err)
	}
	return nil
}

// PruneAudit drops the audit log's months, in UTC, that ended before the
// month before is in. It returns them as 2025-01, oldest first, and
// datastore.ErrInvalid for a time in the future. ownerDB must connect as
// latchkey_owner, since only a partition's owner can drop it. It fails
// rather than wait more than five seconds for a reader of the log.
func PruneAudit(ctx context.Context, ownerDB *sql.DB, before time.Time) (months []string, err error) {
	if before.After(time.Now()) {
		return nil, fmt.Errorf("%w: the audit prune cutoff %s is in the future", datastore.ErrInvalid, before.UTC().Format(time.RFC3339))
	}
	rows, err := ownerDB.QueryContext(ctx, "SELECT latchkey.prune_audit_partitions($1)", before)
	if err != nil {
		return nil, fmt.Errorf("datastore/postgres: prune audit log: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var month string
		if err := rows.Scan(&month); err != nil {
			return nil, fmt.Errorf("datastore/postgres: prune audit log: %w", err)
		}
		months = append(months, month)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("datastore/postgres: prune audit log: %w", err)
	}
	return months, nil
}
