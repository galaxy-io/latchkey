package postgres

import (
	"context"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/internal/policy"
	"github.com/galaxy-io/latchkey/datastore/postgres/sqlcgen"
)

// ListDomains reads every registered domain in name order, and the instance
// revision in the same transaction.
func (s *Store) ListDomains(ctx context.Context) ([]datastore.Domain, uint64, error) {
	var domains []datastore.Domain
	var rev int64
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
		var err error
		if rev, err = q.InstanceRevision(ctx); err != nil {
			return err
		}
		rows, err := q.ListDomains(ctx)
		if err != nil {
			return err
		}
		domains = make([]datastore.Domain, len(rows))
		for i, r := range rows {
			domains[i] = datastore.Domain{Name: r.Name, DisplayName: r.DisplayName.String, LogoURL: r.LogoUrl.String}
		}
		return nil
	})
	return domains, policy.Revision(rev), err
}
