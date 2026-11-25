package main

import (
	"fmt"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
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
				if from, err = parseSince(since, time.Now()); err != nil {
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
	return cmd
}

// parseSince reads --since as a duration back from now, such as 24h, or an
// RFC 3339 time.
func parseSince(value string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(value); err == nil {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("--since must be a duration such as 24h or an RFC 3339 time, not %q", value)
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
