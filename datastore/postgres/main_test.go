//go:build integration

package postgres

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Connection strings for the package's Postgres container, which TestMain
// starts once and sets up with install.sql, the way a real install does.
var ownerDSN, appDSN string

func TestMain(m *testing.M) {
	ctx := context.Background()
	ctr, err := startPostgres(ctx)
	if err != nil {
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
		tcpostgres.WithDatabase("latchkey"),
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
		"psql", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "latchkey",
		"-v", "owner_pw=owner", "-v", "app_pw=app", "-f", "/tmp/install.sql",
	}, tcexec.Multiplexed())
	if err != nil || code != 0 {
		msg, _ := io.ReadAll(out)
		return ctr, fmt.Errorf("install.sql (exit %d): %v %s", code, err, msg)
	}

	super, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return ctr, err
	}
	ownerDSN, err = withUser(super, "latchkey_owner", "owner")
	if err != nil {
		return ctr, err
	}
	appDSN, err = withUser(super, "latchkey_app", "app")
	return ctr, err
}

func withUser(dsn, user, password string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	u.User = url.UserPassword(user, password)
	return u.String(), nil
}

func open(t *testing.T, dsn string) *Store {
	t.Helper()
	s, err := Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
