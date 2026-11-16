//go:build integration

package postgres

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/datastore/storetest"
)

// Writes run as latchkey_app, so the test also proves the runtime role has
// every right the write path uses.
func TestWrites(t *testing.T) {
	t.Parallel()
	s := open(t, appDSN(database(t, migratedTemplate)))
	storetest.Writes(t, s, audits(s))
}

func audits(s *Store) storetest.AuditFunc {
	return func(t *testing.T, tenant string) []storetest.Audit {
		t.Helper()
		var id *string // NULL for the instance
		if tenant != "" {
			id = &tenant
		}
		rows, err := s.pool.Query(t.Context(), `
			SELECT operation, revision, actor, coalesce(impersonator, '') FROM audit_log
			 WHERE tenant_id IS NOT DISTINCT FROM $1::text ORDER BY id`, id)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (storetest.Audit, error) {
			var (
				a   storetest.Audit
				rev int64
			)
			err := row.Scan(&a.Operation, &rev, &a.Actor, &a.Impersonator)
			a.Revision = policy.Revision(rev)
			return a, err
		})
		if err != nil {
			t.Fatal(err)
		}
		return entries
	}
}
