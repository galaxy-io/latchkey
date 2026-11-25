//go:build integration

package postgres

import "testing"

// NewTarget is a fresh database for t, migrated or with only install.sql,
// with its latchkey_app DSN and a Store opened on it. It is for tests in
// package postgres_test, which import packages that import this one.
func NewTarget(t *testing.T, migrated bool) (dsn string, s *Store) {
	t.Helper()
	template := installedTemplate
	if migrated {
		template = migratedTemplate
	}
	db := database(t, template)
	return appDSN(db), open(t, appDSN(db))
}
