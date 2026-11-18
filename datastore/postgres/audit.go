package postgres

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/datastore/postgres/sqlcgen"
)

// ListAudit reads one page of the audit log and its total in one
// consistent transaction.
func (s *Store) ListAudit(ctx context.Context, aq datastore.AuditQuery) ([]datastore.AuditEntry, int, error) {
	since := pgtype.Timestamptz{Time: aq.Since, Valid: !aq.Since.IsZero()}
	var (
		entries []datastore.AuditEntry
		total   int64
	)
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
		var err error
		total, err = q.CountAudit(ctx, sqlcgen.CountAuditParams{TenantID: aq.Tenant, Since: since, Actor: aq.Actor, Entity: aq.Entity})
		if err != nil {
			return err
		}
		rows, err := q.ListAudit(ctx, sqlcgen.ListAuditParams{
			TenantID: aq.Tenant, Since: since, Actor: aq.Actor, Entity: aq.Entity,
			RowOffset: int64(aq.Offset), RowLimit: int64(aq.Limit),
		})
		if err != nil {
			return err
		}
		entries = make([]datastore.AuditEntry, len(rows))
		for i, r := range rows {
			entries[i] = datastore.AuditEntry{
				ID:           strconv.FormatInt(r.ID, 10),
				Tenant:       r.TenantID.String,
				Revision:     policy.Revision(r.Revision),
				Actor:        r.Actor,
				Impersonator: r.Impersonator.String,
				Operation:    r.Operation,
				Before:       r.Before,
				After:        r.After,
				CreatedAt:    r.CreatedAt.Time,
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return entries, int(total), nil
}
