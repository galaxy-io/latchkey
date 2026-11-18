package sqlite

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/datastore/sqlite/sqlcgen"
)

// timeLayout is the format of the timestamp columns' default,
// '%Y-%m-%dT%H:%M:%fZ', in which they compare as strings.
const timeLayout = "2006-01-02T15:04:05.000Z"

// ListAudit reads one page of the audit log and its total in one
// transaction.
func (s *Store) ListAudit(ctx context.Context, aq datastore.AuditQuery) ([]datastore.AuditEntry, int, error) {
	var since string
	if !aq.Since.IsZero() {
		// Stored times have millisecond precision, so round up: an entry
		// from before Since never matches.
		since = aq.Since.UTC().Add(time.Millisecond - 1).Truncate(time.Millisecond).Format(timeLayout)
	}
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
			created, err := parseTime(r.CreatedAt)
			if err != nil {
				return fmt.Errorf("audit entry %d created_at: %w", r.ID, err)
			}
			entries[i] = datastore.AuditEntry{
				ID:           strconv.FormatInt(r.ID, 10),
				Tenant:       r.TenantID.String,
				Revision:     policy.Revision(r.Revision),
				Actor:        r.Actor,
				Impersonator: r.Impersonator.String,
				Operation:    r.Operation,
				Before:       jsonBytes(r.Before.String, r.Before.Valid),
				After:        jsonBytes(r.After.String, r.After.Valid),
				CreatedAt:    created,
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return entries, int(total), nil
}

// jsonBytes is a JSON column's value, nil when it is NULL.
func jsonBytes(s string, valid bool) []byte {
	if !valid {
		return nil
	}
	return []byte(s)
}
