package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
)

// PruneAudit deletes the audit entries created before before and returns
// how many, or datastore.ErrInvalid for a time in the future. SQLite's log
// has no partitions to drop.
func (s *Store) PruneAudit(ctx context.Context, before time.Time) (int64, error) {
	return PruneAudit(ctx, s.db, before)
}

// PruneAudit is Store.PruneAudit for a product with its own *sql.DB.
func PruneAudit(ctx context.Context, db *sql.DB, before time.Time) (int64, error) {
	if before.After(time.Now()) {
		return 0, fmt.Errorf("%w: the audit prune cutoff %s is in the future", datastore.ErrInvalid, before.UTC().Format(time.RFC3339))
	}
	res, err := db.ExecContext(ctx, "DELETE FROM audit_log WHERE created_at < ?", before.UTC().Format(auditTime))
	if err != nil {
		return 0, fmt.Errorf("datastore/sqlite: prune audit log: %w", err)
	}
	return res.RowsAffected()
}
