package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/galaxy-io/latchkey/datastore/internal/policy"
)

// Querier is what PurgeResource needs from the product's connection.
// pgx.Tx, *pgx.Conn and *pgxpool.Pool all have it.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PurgeResource removes every binding on one resource inside the product's
// own transaction, so the purge commits or rolls back with the delete. q
// must connect as the role embedded.WithDBRole named, and kind must be one
// of its domain's. It returns the tenant's new revision, or 0 when nothing
// was bound.
func PurgeResource(ctx context.Context, q Querier, tenant, kind, resourceID string) (uint64, error) {
	var rev *int64
	if err := q.QueryRow(ctx, "SELECT latchkey.purge_resource($1, $2, $3)", tenant, kind, resourceID).Scan(&rev); err != nil {
		return 0, fmt.Errorf("datastore/postgres: purge %s %s: %w", kind, resourceID, err)
	}
	if rev == nil {
		return 0, nil
	}
	return policy.Revision(*rev), nil
}
