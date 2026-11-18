package postgres

import (
	"context"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres/sqlcgen"
)

// ListDomains reads every registered domain in name order.
func (s *Store) ListDomains(ctx context.Context) ([]datastore.Domain, error) {
	var domains []datastore.Domain
	err := s.read(ctx, func(q *sqlcgen.Queries) error {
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
	return domains, err
}
