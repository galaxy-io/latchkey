package main

import (
	"fmt"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

// subjectSources names where a subject came from.
var subjectSources = map[latchkeyv1.SubjectSource]string{
	latchkeyv1.SubjectSource_SUBJECT_SOURCE_JIT:       "JIT",
	latchkeyv1.SubjectSource_SUBJECT_SOURCE_MANUAL:    "Manual",
	latchkeyv1.SubjectSource_SUBJECT_SOURCE_DIRECTORY: "Directory",
	latchkeyv1.SubjectSource_SUBJECT_SOURCE_SCIM:      "SCIM",
}

func (a *cliApp) membersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "members",
		Short: "Manage the tenant's users and service accounts",
	}
	cmd.AddCommand(
		a.membersListCommand(),
		a.membersAddCommand(),
		a.membersUpdateCommand(),
		a.memberActiveCommand("deactivate", "Deactivated", false),
		a.memberActiveCommand("activate", "Activated", true),
	)
	return cmd
}

func (a *cliApp) membersListCommand() *cobra.Command {
	var page pager
	var search string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List members",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req := &latchkeyv1.ListSubjectsRequest{Tenant: tenant, Search: search}
			if req.Pagination, err = page.request(); err != nil {
				return err
			}
			resp, err := s.subjects().ListSubjects(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.printMembers(tenant, resp.Msg, nextCommand(cmd, nil))
		},
	}
	cmd.Flags().StringVar(&search, "search", "", "Show members whose id, name or email contains `TEXT`")
	page.addFlags(cmd, "members")
	return cmd
}

func (a *cliApp) printMembers(tenant string, resp *latchkeyv1.ListSubjectsResponse, command string) error {
	if len(resp.GetSubjects()) == 0 {
		_, err := fmt.Fprintln(a.stdout, "No members.")
		return err
	}
	rows := make([][]string, 0, len(resp.GetSubjects()))
	for _, m := range resp.GetSubjects() {
		status := "Active"
		if !m.GetActive() {
			status = "Deactivated"
		}
		rows = append(rows, []string{
			subjectText(m.GetSubject()), dash(m.GetDisplayName()), dash(m.GetEmail()),
			dash(subjectSources[m.GetSource()]), status,
		})
	}
	columns := []style.Column{
		{Title: "Subject", Role: style.RolePrimary},
		{Title: "Name"},
		{Title: "Email", Role: style.RoleSecondary},
		{Title: "Source", Role: style.RoleSecondary},
		{Title: "Status"},
	}
	return a.printPage(style.New(a.stdout).Title("Members of", tenant), columns, rows, resp.GetPagination(), command)
}

func (a *cliApp) membersAddCommand() *cobra.Command {
	var name, email string
	cmd := &cobra.Command{
		Use:   "add <subject>",
		Short: "Add a user or service account by its IdP id",
		Long: `Add a user or service account by its IdP id, such as user:alice.

Directory sync adds most members. Add one by hand to bind it before it has
signed in.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			subject, err := parseSubject(args[0])
			if err != nil {
				return err
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req := &latchkeyv1.AddSubjectRequest{Tenant: tenant, Subject: subject, DisplayName: name, Email: email}
			resp, err := s.subjects().AddSubject(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Added member "+args[0], resp.Msg.GetRevision())
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Display `NAME`")
	cmd.Flags().StringVar(&email, "email", "", "`EMAIL` address")
	return cmd
}

func (a *cliApp) membersUpdateCommand() *cobra.Command {
	var name, email string
	cmd := &cobra.Command{
		Use:   "update <subject> [--name NAME] [--email EMAIL]",
		Short: "Change a member's display name or email",
		Long: `Change a member's display name or email.

Only what is given changes, and an empty value clears it. Members synced from
the directory are changed there.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			subject, err := parseSubject(args[0])
			if err != nil {
				return err
			}
			req := &latchkeyv1.UpdateSubjectRequest{Subject: subject}
			if cmd.Flags().Changed("name") {
				req.DisplayName = &name
			}
			if cmd.Flags().Changed("email") {
				req.Email = &email
			}
			if req.DisplayName == nil && req.Email == nil {
				return fmt.Errorf("pass --name or --email to change member %s", args[0])
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req.Tenant = tenant
			resp, err := s.subjects().UpdateSubject(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Updated member "+args[0], resp.Msg.GetRevision())
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Display `NAME`")
	cmd.Flags().StringVar(&email, "email", "", "`EMAIL` address")
	return cmd
}

// memberActiveCommand deactivates or activates a member. A deactivated
// member is denied everything, whatever its bindings say.
func (a *cliApp) memberActiveCommand(use, done string, active bool) *cobra.Command {
	short := "Deactivate a member, denying it everything"
	if active {
		short = "Activate a deactivated member"
	}
	return &cobra.Command{
		Use:   use + " <subject>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			subject, err := parseSubject(args[0])
			if err != nil {
				return err
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req := &latchkeyv1.SetSubjectActiveRequest{Tenant: tenant, Subject: subject, Active: active}
			resp, err := s.subjects().SetSubjectActive(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote(done+" member "+args[0], resp.Msg.GetRevision())
		},
	}
}
