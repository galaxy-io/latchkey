package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/galaxy-io/latchkey/cmd/internal/persistence"
)

func main() {
	migrateOnly := flag.Bool("migrate", false, "apply datastore migrations and exit")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, *migrateOnly)
	stop()
	if err != nil {
		slog.Error("server exited", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, migrateOnly bool) error {
	if migrateOnly {
		if err := persistence.MigrateFromEnv(ctx); err != nil {
			return err
		}
		slog.InfoContext(ctx, "migrations applied")
		return nil
	}
	if err := persistence.CheckFromEnv(ctx); err != nil {
		return err
	}
	return errors.New("Hmm there's nothing here yet ...")
}
