//go:build integration

package postgres

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// superDSN connects as the superuser to the postgres database, for creating
// and dropping test databases.
var superDSN string

const (
	installedTemplate = "latchkey_installed"
	migratedTemplate  = "latchkey_migrated"
)

// TestMain starts one Postgres container for the package and prepares two
// template databases from it:
//
//   - installed: install.sql has run, as in a real install, but no migration.
//   - migrated: installed plus every migration.
//
// Each test clones the template it needs into its own database (a file
// copy, so it is fast) and drops it afterward. Tests share no rows, so they
// can rerun with -count and run in parallel.
func TestMain(m *testing.M) {
	ctx := context.Background()
	ctr, err := startPostgres(ctx)
	if err != nil {
		log.Fatal(err)
	}
	if err := prepareTemplates(ctx); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	if err := testcontainers.TerminateContainer(ctr); err != nil {
		log.Print(err)
	}
	os.Exit(code)
}

func startPostgres(ctx context.Context) (*tcpostgres.PostgresContainer, error) {
	image := os.Getenv("POSTGRES_IMAGE")
	if image == "" {
		image = "docker.io/library/postgres:16"
	}
	ctr, err := tcpostgres.Run(ctx, image,
		tcpostgres.WithDatabase(installedTemplate),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		return nil, fmt.Errorf("start postgres: %w", err)
	}

	// install.sql uses psql variables, so run it with psql inside the container.
	if err := ctr.CopyFileToContainer(ctx, "install.sql", "/tmp/install.sql", 0o644); err != nil {
		return ctr, fmt.Errorf("copy install.sql: %w", err)
	}
	code, out, err := ctr.Exec(ctx, []string{
		"psql", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", installedTemplate,
		"-v", "owner_pw=owner", "-v", "app_pw=app", "-f", "/tmp/install.sql",
	}, tcexec.Multiplexed())
	if err != nil || code != 0 {
		msg, _ := io.ReadAll(out)
		return ctr, fmt.Errorf("install.sql (exit %d): %v %s", code, err, msg)
	}
	// Admin statements connect to the postgres database, since a database
	// being copied as a template must have no connections.
	conn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return ctr, err
	}
	u, err := url.Parse(conn)
	if err != nil {
		return ctr, err
	}
	u.Path = "/postgres"
	superDSN = u.String()
	return ctr, nil
}

// prepareTemplates copies the installed database and migrates the copy. A
// database being copied must have no open connections, so each step closes
// its own before the next.
func prepareTemplates(ctx context.Context) error {
	if err := exec(ctx, superDSN, "CREATE DATABASE "+migratedTemplate+" TEMPLATE "+installedTemplate); err != nil {
		return err
	}
	owner, err := Open(ctx, ownerDSN(migratedTemplate))
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	return owner.Migrate(ctx)
}

var databases atomic.Int64

// database clones template into a new database for t, drops it when t ends,
// and returns its name.
func database(t *testing.T, template string) string {
	t.Helper()
	name := fmt.Sprintf("test_%d", databases.Add(1))
	if err := exec(t.Context(), superDSN, "CREATE DATABASE "+name+" TEMPLATE "+template); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := exec(context.Background(), superDSN, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	return name
}

// connString is the connection string for dbName as user.
func connString(dbName, user, password string) string {
	u, err := url.Parse(superDSN)
	if err != nil {
		panic(err)
	}
	u.User = url.UserPassword(user, password)
	u.Path = "/" + dbName
	return u.String()
}

func ownerDSN(dbName string) string { return connString(dbName, "latchkey_owner", "owner") }
func appDSN(dbName string) string   { return connString(dbName, "latchkey_app", "app") }

// open opens a Store for t and closes it when t ends.
func open(t *testing.T, dsn string) *Store {
	t.Helper()
	s, err := Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// exec runs one statement on its own connection, which it closes, so the
// connection never blocks a later CREATE DATABASE ... TEMPLATE.
func exec(ctx context.Context, dsn, sql string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = conn.Exec(ctx, sql)
	return err
}
