//go:build integration

package postgres_test

import (
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres"
)

func TestMigrate(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, installedTemplate)

	// Before migrating, the runtime refuses to start.
	if err := open(t, appDSN(db)).CheckSchema(ctx); !errors.Is(err, datastore.ErrSchemaBehind) {
		t.Fatalf("CheckSchema before migrating = %v, want ErrSchemaBehind", err)
	}

	// Two runners on a fresh database at once: the advisory lock serializes
	// them and both succeed.
	runners := []*postgres.Store{open(t, ownerDSN(db)), open(t, ownerDSN(db))}
	var wg sync.WaitGroup
	errs := make([]error, len(runners))
	for i, s := range runners {
		wg.Go(func() { errs[i] = s.Migrate(ctx) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	// The runtime role can read the schema version but not change it.
	app := open(t, appDSN(db))
	if err := app.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB(t, appDSN(db)).ExecContext(ctx, "DELETE FROM goose_db_version"); err == nil {
		t.Error("latchkey_app can write goose_db_version")
	}

	// This month's audit partition and the next two exist.
	var months int
	err := sqlDB(t, ownerDSN(db)).QueryRowContext(ctx, `
		SELECT count(*) FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
		 WHERE i.inhparent = 'latchkey.audit_log'::regclass
		   AND c.relname <> 'audit_log_default'
		   AND c.relname >= 'audit_log_' || to_char(now() AT TIME ZONE 'UTC', 'YYYY_MM')`).Scan(&months)
	if err != nil {
		t.Fatal(err)
	}
	if months < 3 {
		t.Errorf("audit partitions from this month on = %d, want at least 3", months)
	}
	assertBoundary(t, db)

	// install.sql borrowed latchkey_owner only to create the schema.
	var acts bool
	if err := sqlDB(t, ownerDSN(db)).QueryRowContext(ctx, "SELECT pg_has_role('installer', 'latchkey_owner', 'SET')").Scan(&acts); err != nil {
		t.Fatal(err)
	}
	if acts {
		t.Error("install.sql's installer can still act as latchkey_owner")
	}
}

// Migrate refuses to grant anything unless it runs as latchkey_owner on a
// latchkey schema that latchkey_owner owns. Otherwise the role that created
// or owns the schema could replace Latchkey's tables, or a product's own
// role would have its defaults changed.
func TestMigrateRefuses(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		setup string // as the superuser, before migrating
		user  string
	}{
		"no schema": {setup: "DROP SCHEMA latchkey", user: "latchkey_owner"},
		// A role that created the schema first and let latchkey_owner in.
		"schema owned by another": {
			setup: "ALTER SCHEMA latchkey OWNER TO latchkey_app; GRANT USAGE, CREATE ON SCHEMA latchkey TO latchkey_owner",
			user:  "latchkey_owner",
		},
		// An admin DSN by mistake, which Postgres itself would let through.
		"connected as another role": {user: "postgres"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := database(t, installedTemplate)
			if c.setup != "" {
				if err := exec(t.Context(), connString(db, "postgres", "postgres"), c.setup); err != nil {
					t.Fatal(err)
				}
			}
			password := map[string]string{"latchkey_owner": "owner", "postgres": "postgres"}[c.user]
			err := open(t, connString(db, c.user, password)).Migrate(t.Context())
			if !errors.Is(err, postgres.ErrBoundary) {
				t.Fatalf("Migrate = %v, want ErrBoundary", err)
			}
			var granted bool
			if err := sqlDB(t, connString(db, "postgres", "postgres")).QueryRowContext(t.Context(),
				"SELECT EXISTS (SELECT FROM pg_default_acl)").Scan(&granted); err != nil {
				t.Fatal(err)
			}
			if granted {
				t.Error("Migrate set default privileges before refusing")
			}
		})
	}
}

// A database set up by v0.1.0's install.sql, which also gave the grants and
// default privileges, migrates and keeps the same boundary.
func TestMigrateOverV010Install(t *testing.T) {
	t.Parallel()
	db := database(t, installedTemplate)
	script, err := os.ReadFile("testdata/boundary-0.1.0.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Also give PUBLIC the schema, as a tool other than install.sql might.
	if err := exec(t.Context(), connString(db, "postgres", "postgres"), string(script)+"; GRANT USAGE ON SCHEMA latchkey TO PUBLIC"); err != nil {
		t.Fatal(err)
	}
	if err := open(t, ownerDSN(db)).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertBoundary(t, db)
}

// assertBoundary checks each row of the database boundary table in
// docs/pages/guides/deployment/overview.mdx:
//
//   - latchkey_owner owns the latchkey schema and every object in it.
//   - latchkey_app reads and writes policy tables, reads and inserts the
//     audit log but never updates or deletes it, and has no DDL.
//   - latchkey_purger may execute latchkey.purge_resource and nothing else.
//
// and that PUBLIC gets nothing, including on a function a later migration
// adds, which the probe stands in for.
func assertBoundary(t *testing.T, db string) {
	t.Helper()
	if err := exec(t.Context(), ownerDSN(db), "CREATE FUNCTION latchkey.boundary_probe() RETURNS int LANGUAGE sql AS 'SELECT 1'"); err != nil {
		t.Fatal(err)
	}
	const (
		tables   = "FROM pg_class WHERE relnamespace = 'latchkey'::regnamespace AND relkind IN ('r', 'p')"
		policy   = tables + " AND relname <> 'goose_db_version' AND relname NOT LIKE 'audit_log%'"
		audit    = tables + " AND relname LIKE 'audit_log%'"
		funcs    = "FROM pg_proc WHERE pronamespace = 'latchkey'::regnamespace"
		purge    = "'latchkey.purge_resource(text, text, text)'"
		appTable = "has_table_privilege('latchkey_app', oid, "
	)
	checks := []struct {
		query string
		want  bool
	}{
		{"SELECT nspowner = 'latchkey_owner'::regrole FROM pg_namespace WHERE nspname = 'latchkey'", true},
		{"SELECT bool_and(relowner = 'latchkey_owner'::regrole) FROM pg_class WHERE relnamespace = 'latchkey'::regnamespace", true},
		{"SELECT bool_and(proowner = 'latchkey_owner'::regrole) " + funcs, true},

		{"SELECT has_schema_privilege('latchkey_app', 'latchkey', 'USAGE')", true},
		{"SELECT has_schema_privilege('latchkey_app', 'latchkey', 'CREATE')", false},
		{"SELECT has_database_privilege('latchkey_app', current_database(), 'CREATE')", false},
		{"SELECT count(*) > 0 " + policy, true},
		{"SELECT bool_and(" + appTable + "'SELECT')) " + policy, true},
		{"SELECT bool_and(" + appTable + "'INSERT')) " + policy, true},
		{"SELECT bool_and(" + appTable + "'UPDATE')) " + policy, true},
		{"SELECT bool_and(" + appTable + "'DELETE')) " + policy, true},
		{"SELECT bool_or(" + appTable + "'TRUNCATE')) " + tables, false},
		{"SELECT count(*) > 1 " + audit, true},
		{"SELECT bool_and(" + appTable + "'SELECT')) " + audit, true},
		{"SELECT bool_and(" + appTable + "'INSERT')) " + audit, true},
		{"SELECT bool_or(" + appTable + "'UPDATE')) " + audit, false},
		{"SELECT bool_or(" + appTable + "'DELETE')) " + audit, false},
		{"SELECT has_table_privilege('latchkey_app', 'latchkey.goose_db_version', 'SELECT')", true},
		{"SELECT has_table_privilege('latchkey_app', 'latchkey.goose_db_version', 'INSERT')", false},
		{"SELECT has_function_privilege('latchkey_app', " + purge + ", 'EXECUTE')", false},

		{"SELECT has_schema_privilege('latchkey_purger', 'latchkey', 'USAGE')", true},
		{"SELECT has_function_privilege('latchkey_purger', " + purge + ", 'EXECUTE')", true},
		{"SELECT bool_or(has_table_privilege('latchkey_purger', oid, 'SELECT')) " + tables, false},

		{"SELECT has_schema_privilege('public', 'latchkey', 'USAGE')", false},
		{"SELECT has_schema_privilege('public', 'latchkey', 'CREATE')", false},
		{"SELECT bool_or(has_function_privilege('public', oid, 'EXECUTE')) " + funcs, false},
		{"SELECT bool_or(has_table_privilege('public', oid, 'SELECT')) " + tables, false},
		{"SELECT has_database_privilege('latchkey_owner', current_database(), 'CREATE')", false},
	}
	super := sqlDB(t, connString(db, "postgres", "postgres"))
	for _, c := range checks {
		var got bool
		if err := super.QueryRowContext(t.Context(), c.query).Scan(&got); err != nil {
			t.Errorf("%s: %v", c.query, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s = %v, want %v", c.query, got, c.want)
		}
	}
}

// A schema one migration behind the build makes the runtime refuse to start.
func TestCheckSchemaBehindByOne(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := database(t, migratedTemplate)
	// Forget the newest migration, as if this build shipped one more.
	if err := exec(ctx, connString(db, "postgres", "postgres"),
		"DELETE FROM latchkey.goose_db_version WHERE version_id = (SELECT max(version_id) FROM latchkey.goose_db_version)"); err != nil {
		t.Fatal(err)
	}
	if err := open(t, appDSN(db)).CheckSchema(ctx); !errors.Is(err, datastore.ErrSchemaBehind) {
		t.Fatalf("CheckSchema one migration behind = %v, want ErrSchemaBehind", err)
	}
}
