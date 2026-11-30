package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

func (a *cliApp) auditCommand() *cobra.Command {
	var (
		since    string
		instance bool
		limit    int32
		next     string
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
			if limit < 1 {
				return errors.New("--limit must be at least 1")
			}
			var from time.Time
			if since != "" {
				if from, err = parseSince(since, time.Now()); err != nil {
					return err
				}
				req.Since = timestamppb.New(from)
			}
			req.Pagination = &latchkeyv1.PaginationRequest{PageSize: limit}
			if next != "" {
				req.Pagination.Cursor = &next
			}
			resp, err := s.audit().ListAuditEntries(cmd.Context(), connect.NewRequest(&req))
			if err != nil {
				return s.failed(err)
			}
			return a.printAudit(req.GetTenant(), resp.Msg, nextCommand(cmd, from))
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "Show entries since `TIME`, a duration back from now such as 24h or an RFC 3339 time")
	cmd.Flags().StringVar(&req.Actor, "actor", "", "Show writes by `SUBJECT`, such as user:alice")
	cmd.Flags().StringVar(&req.Entity, "entity", "", "Show writes to `ENTITY`, such as binding or role")
	cmd.Flags().BoolVar(&instance, "instance", false, "Read the instance's log instead of the tenant's (operators)")
	cmd.Flags().Int32Var(&limit, "limit", 50, "Show at most `N` entries")
	cmd.Flags().StringVar(&next, "next", "", "Show the page after `CURSOR`")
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

// nextCommand is the invocation that shows the page after this one: the
// command with every flag it was given except --next, and --since fixed at
// from so the window does not move between pages.
func nextCommand(cmd *cobra.Command, from time.Time) string {
	parts := []string{cmd.CommandPath()}
	cmd.Flags().Visit(func(f *pflag.Flag) {
		switch {
		case f.Name == "next":
		case f.Name == "since":
			parts = append(parts, "--since", from.UTC().Format(time.RFC3339Nano))
		case f.Value.Type() == "bool" && f.Value.String() == "true":
			parts = append(parts, "--"+f.Name)
		case f.Value.Type() == "bool":
			parts = append(parts, "--"+f.Name+"=false")
		default:
			parts = append(parts, "--"+f.Name, shellQuote(f.Value.String()))
		}
	})
	return strings.Join(parts, " ")
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// shellQuote quotes value for a POSIX shell when it needs quoting.
func shellQuote(value string) string {
	if shellSafe.MatchString(value) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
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
	if err := a.table(title, columns, rows); err != nil {
		return err
	}
	page := resp.GetPagination()
	if page.GetNextCursor() == "" {
		return nil
	}
	_, err := fmt.Fprintf(a.stdout, "\n%s Showing %d of %d. To display the next page, run %s\n",
		p.Accent(">"), len(rows), page.GetTotal(), p.Bold("`"+command+" --next "+page.GetNextCursor()+"`"))
	return err
}
