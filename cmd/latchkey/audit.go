package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
	"github.com/galaxy-io/latchkey/datastore/postgres"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
)

func (a *cliApp) auditCommand() *cobra.Command {
	var (
		since    string
		instance bool
		page     pager
		req      latchkeyv1.ListAuditEntriesRequest
	)
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Read the audit log",
		Long: `Read the audit log, newest first.

Shows the context's tenant's log, which needs its Admin. --instance shows
the instance's log of domains and kinds instead, which needs an operator.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.session()
			if err != nil {
				return err
			}
			if !instance {
				if req.Tenant, err = s.requireTenant(); err != nil {
					return err
				}
			}
			if req.Pagination, err = page.request(); err != nil {
				return err
			}
			var from time.Time
			if since != "" {
				if from, err = parseBack("since", since, time.Now()); err != nil {
					return err
				}
				req.Since = timestamppb.New(from)
				// The next page's command keeps this window, not one that
				// moves with the clock.
				if err := cmd.Flags().Set("since", from.UTC().Format(time.RFC3339Nano)); err != nil {
					return err
				}
			}
			resp, err := s.audit().ListAuditEntries(cmd.Context(), connect.NewRequest(&req))
			if err != nil {
				return s.failed(err)
			}
			return a.printAudit(req.GetTenant(), resp.Msg, nextCommand(cmd, nil))
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "Show entries since `TIME`, a duration back from now such as 24h or an RFC 3339 time")
	cmd.Flags().StringVar(&req.Actor, "actor", "", "Show writes by `SUBJECT`, such as user:alice")
	cmd.Flags().StringVar(&req.Entity, "entity", "", "Show writes to `ENTITY`, such as binding or role")
	cmd.Flags().BoolVar(&instance, "instance", false, "Read the instance's log instead of the tenant's (operators)")
	page.addFlags(cmd, "entries")
	cmd.AddCommand(a.auditPruneCommand())
	return cmd
}

// parseBack reads a flag as a duration back from now, such as 24h, or an
// RFC 3339 time.
func parseBack(flag, value string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(value); err == nil {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("--%s must be a duration such as 24h or an RFC 3339 time, not %q", flag, value)
}

// auditPruneCommand works on the database itself, so it takes no context
// and needs no login.
func (a *cliApp) auditPruneCommand() *cobra.Command {
	var (
		db, olderThan string
		force         bool
	)
	cmd := &cobra.Command{
		Use:   "prune --db <postgres-dsn|sqlite:path> --older-than <time> [--force]",
		Short: "Remove old audit entries from the database (operators)",
		Long: `Remove old audit entries from the database itself.

On Postgres, connect as latchkey_owner with the password in PGPASSWORD. The
log is kept by month, so the months, in UTC, that ended before the cutoff's
month are dropped whole. On SQLite, every entry older than the cutoff is
deleted, which needs write access to the file. Stop the product first, as
a write it makes at the same moment can fail.`,
		Args:        cobra.NoArgs,
		Annotations: map[string]string{needsNoContext: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			before, err := parseBack("older-than", olderThan, time.Now())
			if err != nil {
				return err
			}
			prune, err := auditPruner(db)
			if err != nil {
				return err
			}
			if ok, err := a.confirmDelete(force, "Remove the audit entries from before "+before.UTC().Format(time.RFC3339)+"?"); err != nil || !ok {
				return err
			}
			pruned, err := prune(cmd.Context(), before)
			if err != nil {
				return err
			}
			return printSuccess(a.statusWriter(), pruned)
		},
	}
	cmd.Flags().StringVar(&db, "db", "", "The database as `DSN`, a Postgres DSN or sqlite:<path>")
	cmd.Flags().StringVar(&olderThan, "older-than", "", "Remove entries older than `TIME`, a duration back from now such as 9600h or an RFC 3339 time")
	cmd.Flags().BoolVar(&force, "force", false, "Prune without confirmation")
	_ = cmd.MarkFlagRequired("db")
	_ = cmd.MarkFlagRequired("older-than")
	return cmd
}

// auditPruner reads --db and returns what prunes that database's audit log
// to a cutoff and says what it removed.
func auditPruner(db string) (func(ctx context.Context, before time.Time) (string, error), error) {
	if path, ok := strings.CutPrefix(db, "sqlite:"); ok {
		// Opening would create a missing file.
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
		return func(ctx context.Context, before time.Time) (string, error) {
			store, err := sqlite.Open(path)
			if err != nil {
				return "", err
			}
			defer func() { _ = store.Close() }()
			deleted, err := store.PruneAudit(ctx, before)
			return fmt.Sprintf("Pruned %d audit entries from before %s", deleted, before.UTC().Format(time.RFC3339)), err
		}, nil
	}
	// An empty DSN would connect to whatever the PG* environment names.
	if strings.TrimSpace(db) == "" {
		return nil, errors.New("--db is empty")
	}
	cfg, err := pgx.ParseConfig(db)
	if err != nil {
		return nil, fmt.Errorf("--db must be a Postgres DSN or sqlite:<path>: %w", err)
	}
	return func(ctx context.Context, before time.Time) (string, error) {
		// A plain connection fails at once when the database, role or
		// password is wrong, where a Store waits for the database to start.
		owner := stdlib.OpenDB(*cfg)
		defer func() { _ = owner.Close() }()
		months, err := postgres.PruneAudit(ctx, owner, before)
		if len(months) == 0 {
			return "No month of audit entries ended before " + before.UTC().Format("2006-01"), err
		}
		return "Pruned the audit months " + strings.Join(months, ", "), err
	}, nil
}

func (a *cliApp) printAudit(tenant string, resp *latchkeyv1.ListAuditEntriesResponse, command string) error {
	if len(resp.GetEntries()) == 0 {
		_, err := fmt.Fprintln(a.stdout, "No audit entries.")
		return err
	}
	p := style.New(a.stdout)
	rows := make([][]string, 0, len(resp.GetEntries()))
	for _, e := range resp.GetEntries() {
		actor := e.GetActor()
		if e.GetImpersonator() != "" {
			actor = e.GetImpersonator() + " as " + actor
		}
		rows = append(rows, []string{
			e.GetCreatedAt().AsTime().Local().Format("2006-01-02 15:04:05"),
			strconv.FormatUint(e.GetRevision(), 10),
			actor,
			e.GetOperation(),
		})
	}
	columns := []style.Column{
		{Title: "Time", Role: style.RoleSecondary},
		{Title: "Revision", Role: style.RoleNumber},
		{Title: "Actor", Role: style.RolePrimary},
		{Title: "Operation"},
	}
	title := p.Title("Audit log of", tenant)
	if tenant == "" {
		title = p.Title("Audit log of the instance", "")
	}
	return a.printPage(title, columns, rows, resp.GetPagination(), command)
}
