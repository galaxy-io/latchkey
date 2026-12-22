// Command server runs the Latchkey API. With -migrate it applies datastore
// migrations and exits. config.go lists what it reads from the environment.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/galaxy-io/latchkey/cmd/internal/gateway"
	"github.com/galaxy-io/latchkey/cmd/internal/health"
	"github.com/galaxy-io/latchkey/cmd/internal/otel"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/identity"
	"github.com/galaxy-io/latchkey/identity/oidc"
	"github.com/galaxy-io/latchkey/server"
	"github.com/galaxy-io/latchkey/ui"
	"github.com/galaxy-io/latchkey/version"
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
	// metricsFlushTimeout bounds the last metrics export on exit.
	metricsFlushTimeout = 5 * time.Second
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
	cfg, err := Load()
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	store, err := cfg.Datastore.Open(ctx)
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
	// Deferred first, so the last metrics are flushed after everything
	// that records them has stopped.
	flushMetrics, err := exportMetrics(ctx)
	if err != nil {
		return err
	}
	defer flushMetrics()

	authenticator, tokens, err := authenticators(ctx, cfg)
	if err != nil {
		return err
	}
	if err := bootstrap(ctx, store, cfg.Bootstrap); err != nil {
		return err
	}
	api, err := server.New(ctx, store, authenticator, cfg.Authority, server.WithMaxStaleness(cfg.MaxStaleness))
	if err != nil {
		return err
	}
	console, err := uiHandler(cfg.UI, tokens)
	if err != nil {
		return err
	}
	defer background(ctx, api)()

	var probes health.State
	mux := http.NewServeMux()
	probes.Mount(mux)
	// Which build is running is not a secret, and a rollout needs to read
	// it before it has a token.
	mux.Handle("/version", version.Handler())
	api.Mount(mux)
	// The admin UI's files hold no data, so they are served without
	// authentication. Every call the UI makes is authenticated.
	mux.Handle("/", console)

	ln, err := net.Listen("tcp", cfg.Addr)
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
	slog.InfoContext(ctx, "server started", "version", version.Version, "address", ln.Addr().String(), "domains", len(cfg.Authority.Owners), "operators", len(cfg.Authority.Operators), "ui_embedded", ui.Embedded)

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

// background keeps the snapshot current, saves new users and maintains the
// audit log, and returns what stops that and waits for it. The work
// outlives the signal, through the drain and shutdown, and is stopped only
// after them, before the store closes.
func background(ctx context.Context, api *server.Server) (stop func()) {
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		api.Run(runCtx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// exportMetrics starts the metrics export the environment configures and
// returns what flushes and stops it, within metricsFlushTimeout.
func exportMetrics(ctx context.Context) (flush func(), err error) {
	shutdown, err := otel.FromEnv(ctx)
	if err != nil {
		return nil, err
	}
	return func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), metricsFlushTimeout)
		defer cancel()
		if err := shutdown(flushCtx); err != nil {
			slog.Warn("flushing metrics failed", "error", err)
		}
	}, nil
}

// bootstrap provisions the bootstrap tenant with its first Admin and its
// starting groups. They are bound only when the tenant is created, so an
// Admin's later changes survive every restart. A nil b does nothing.
func bootstrap(ctx context.Context, store datastore.Writer, b *Bootstrap) error {
	if b == nil {
		return nil
	}
	created, _, err := store.EnsureTenant(ctx, b.Tenant, b.Admin, datastore.Actor{ID: "bootstrap"}, b.Groups...)
	if err != nil {
		return fmt.Errorf("bootstrap tenant %s: %w", b.Tenant, err)
	}
	if created {
		slog.InfoContext(ctx, "tenant bootstrapped", "tenant", b.Tenant, "admin", b.Admin, "groups", len(b.Groups))
	} else {
		slog.InfoContext(ctx, "bootstrap tenant exists, so its Admin and groups were left alone", "tenant", b.Tenant)
	}
	return nil
}

// authenticators returns what authenticates every caller, and the part of it
// that verifies bearer tokens, which knows where the admin UI signs in.
func authenticators(ctx context.Context, cfg Config) (identity.Authenticator, *oidc.Authenticator, error) {
	tokens, err := oidc.New(ctx, cfg.Identity)
	if err != nil {
		return nil, nil, err
	}
	if cfg.Gateway == nil {
		return tokens, tokens, nil
	}
	all, err := gateway.New(ctx, *cfg.Gateway, cfg.Identity.Audience, tokens)
	if err != nil {
		return nil, nil, err
	}
	return all, tokens, nil
}

// uiHandler serves the admin UI. Its sign-in may call the endpoints the
// users' issuer named when the authenticator discovered it.
func uiHandler(c ui.Config, tokens *oidc.Authenticator) (http.Handler, error) {
	if c.OIDC != nil {
		o := *c.OIDC
		o.Endpoints = tokens.UserEndpoints()
		c.OIDC = &o
	}
	return ui.Handler(c)
}
