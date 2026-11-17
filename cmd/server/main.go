// Command server runs the Latchkey API. With -migrate it applies datastore
// migrations and exits. LATCHKEY_BOOTSTRAP_TENANT and LATCHKEY_BOOTSTRAP_ADMIN
// provision the first tenant and its first Admin at startup.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/galaxy-io/latchkey/cmd/internal/authority"
	"github.com/galaxy-io/latchkey/cmd/internal/health"
	"github.com/galaxy-io/latchkey/cmd/internal/identity"
	"github.com/galaxy-io/latchkey/cmd/internal/persistence"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/server"
)

const (
	// drainDelay is how long a stopping server keeps serving after failing
	// readiness, so Kubernetes can take it out of the Service first.
	drainDelay = 5 * time.Second
	// shutdownTimeout bounds the wait for requests still in flight.
	shutdownTimeout = 10 * time.Second
	// readTimeout bounds reading a whole request, body included, so a client
	// that withholds its body cannot hold a connection open.
	readTimeout = 30 * time.Second
	// idleTimeout closes keep-alive connections nobody is using.
	idleTimeout = 2 * time.Minute
)

func main() {
	migrateOnly := flag.Bool("migrate", false, "apply datastore migrations and exit")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, a second one exits at once.
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := run(ctx, *migrateOnly)
	stop()
	if err != nil {
		slog.Error("server exited", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, migrateOnly bool) error {
	store, err := persistence.FromEnv(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	if migrateOnly {
		if err := store.Migrate(ctx); err != nil {
			return err
		}
		slog.InfoContext(ctx, "migrations applied")
		return nil
	}
	if err := store.CheckSchema(ctx); err != nil {
		return err
	}

	authenticator, err := identity.FromEnv(ctx)
	if err != nil {
		return err
	}
	who, err := authority.FromEnv()
	if err != nil {
		return err
	}
	if err := bootstrap(ctx, store); err != nil {
		return err
	}
	api, err := server.New(ctx, store, authenticator, who)
	if err != nil {
		return err
	}

	var probes health.State
	mux := http.NewServeMux()
	probes.Mount(mux)
	api.Mount(mux)

	addr := cmp.Or(os.Getenv("LATCHKEY_SERVER_ADDR"), ":8080")
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	probes.MarkStarted()
	slog.InfoContext(ctx, "server started", "address", ln.Addr().String(), "domains", len(who.Owners), "operators", len(who.Operators))

	select {
	case err := <-errCh:
		return fmt.Errorf("server listener: %w", err)
	case <-ctx.Done():
	}
	// Fail readiness, keep serving while Kubernetes stops routing here, then
	// wait for the requests still in flight.
	slog.Info("server stopping", "drain", drainDelay)
	probes.MarkStopping()
	time.Sleep(drainDelay)
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	slog.Info("server stopped")
	return nil
}

// bootstrap provisions the tenant LATCHKEY_BOOTSTRAP_TENANT names, with
// LATCHKEY_BOOTSTRAP_ADMIN as its first Admin. The Admin is bound only when
// the tenant is created, so an Admin's later changes survive every restart.
func bootstrap(ctx context.Context, store datastore.Writer) error {
	tenant, adminID := os.Getenv("LATCHKEY_BOOTSTRAP_TENANT"), os.Getenv("LATCHKEY_BOOTSTRAP_ADMIN")
	if tenant == "" && adminID == "" {
		return nil
	}
	if tenant == "" || adminID == "" {
		return errors.New("LATCHKEY_BOOTSTRAP_TENANT and LATCHKEY_BOOTSTRAP_ADMIN must be set together")
	}
	admin, err := engine.ParseSubject(adminID)
	if err != nil {
		return fmt.Errorf("LATCHKEY_BOOTSTRAP_ADMIN: %w", err)
	}
	created, _, err := store.EnsureTenant(ctx, tenant, &admin, datastore.Actor{ID: "bootstrap"})
	if err != nil {
		return fmt.Errorf("bootstrap tenant %s: %w", tenant, err)
	}
	if created {
		slog.InfoContext(ctx, "tenant bootstrapped", "tenant", tenant, "admin", admin.String())
	} else {
		slog.InfoContext(ctx, "bootstrap tenant exists; LATCHKEY_BOOTSTRAP_ADMIN applies only when it is created", "tenant", tenant)
	}
	return nil
}
