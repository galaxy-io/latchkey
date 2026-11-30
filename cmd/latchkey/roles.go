package main

import (
	"fmt"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

// parsePermissions reads --allow values, each KIND:ACTION.
func parsePermissions(values []string) ([]*latchkeyv1.Permission, error) {
	permissions := make([]*latchkeyv1.Permission, 0, len(values))
	for _, value := range values {
		kind, name, _ := strings.Cut(value, ":")
		action, ok := actions[name]
		if kind == "" || !ok {
			return nil, fmt.Errorf("--allow %q must be KIND:ACTION, such as filament.pipeline:read, with an action of read, create, update, delete, invoke or use", value)
		}
		permissions = append(permissions, &latchkeyv1.Permission{KindPattern: kind, Action: action})
	}
	return permissions, nil
}

func (a *cliApp) rolesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "roles",
		Short: "Manage custom roles",
		Long: `Manage custom roles.

A role allows actions on kinds. --allow takes KIND:ACTION, where the kind
is exact, such as filament.pipeline, or a domain wildcard, such as
filament.*. admin, creator and viewer are built in.`,
	}
	cmd.AddCommand(
		a.rolesListCommand(),
		a.rolesShowCommand(),
		a.rolesCreateCommand(),
		a.rolesUpdateCommand(),
		a.rolesDeleteCommand(),
	)
	return cmd
}

func (a *cliApp) rolesListCommand() *cobra.Command {
	var page pager
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List roles",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req := &latchkeyv1.ListRolesRequest{Tenant: tenant}
			if req.Pagination, err = page.request(); err != nil {
				return err
			}
			resp, err := s.roles().ListRoles(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			rows := make([][]string, 0, len(resp.Msg.GetRoles()))
			for _, r := range resp.Msg.GetRoles() {
				kind := "Custom"
				if r.GetBuiltin() {
					kind = "Built-in"
				}
				rows = append(rows, []string{r.GetName(), kind, dash(r.GetDescription()), strconv.Itoa(len(r.GetPermissions()))})
			}
			columns := []style.Column{
				{Title: "Role", Role: style.RolePrimary},
				{Title: "Type", Role: style.RoleSecondary},
				{Title: "Description"},
				{Title: "Permissions", Role: style.RoleNumber},
			}
			title := style.New(a.stdout).Title("Roles in", tenant)
			return a.printPage(title, columns, rows, resp.Msg.GetPagination(), nextCommand(cmd, nil))
		},
	}
	page.addFlags(cmd, "roles")
	return cmd
}

func (a *cliApp) rolesShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <role>",
		Short: "Show what a role allows",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			resp, err := s.roles().GetRole(cmd.Context(), connect.NewRequest(&latchkeyv1.GetRoleRequest{Tenant: tenant, Role: args[0]}))
			if err != nil {
				return s.failed(err)
			}
			role := resp.Msg.GetRole()
			p := style.New(a.stdout)
			if _, err := fmt.Fprintf(a.stdout, "%s\n\n%s%s\n\n", p.Title("Role", role.GetName()), style.Indent, dash(role.GetDescription())); err != nil {
				return err
			}
			if len(role.GetPermissions()) == 0 {
				_, err := fmt.Fprintf(a.stdout, "%sIt allows nothing yet.\n", style.Indent)
				return err
			}
			rows := make([][]string, 0, len(role.GetPermissions()))
			for _, permission := range role.GetPermissions() {
				rows = append(rows, []string{permission.GetKindPattern(), actionName(permission.GetAction())})
			}
			columns := []style.Column{{Title: "Kind", Role: style.RolePrimary}, {Title: "Action"}}
			_, err = fmt.Fprint(a.stdout, p.Grid(a.layout, columns, rows))
			return err
		},
	}
}

func (a *cliApp) rolesCreateCommand() *cobra.Command {
	var allow []string
	var description string
	cmd := &cobra.Command{
		Use:     "create <name> --allow KIND:ACTION...",
		Short:   "Create a custom role",
		Example: "  latchkey roles create editor --allow filament.pipeline:read --allow filament.pipeline:update",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			permissions, err := parsePermissions(allow)
			if err != nil {
				return err
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req := &latchkeyv1.CreateRoleRequest{Tenant: tenant, Name: args[0], Description: description, Permissions: permissions}
			resp, err := s.roles().CreateRole(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Created role "+resp.Msg.GetRole().GetName(), resp.Msg.GetRevision())
		},
	}
	cmd.Flags().StringArrayVar(&allow, "allow", nil, "Allow `KIND:ACTION`, repeated for each permission")
	cmd.Flags().StringVar(&description, "description", "", "What the role is for, as `TEXT`")
	_ = cmd.MarkFlagRequired("allow")
	return cmd
}

func (a *cliApp) rolesUpdateCommand() *cobra.Command {
	var allow []string
	var description string
	cmd := &cobra.Command{
		Use:   "update <role> [--allow KIND:ACTION...] [--description TEXT]",
		Short: "Change a custom role's permissions or description",
		Long: `Change a custom role's permissions or description.

Only what is given changes. --allow replaces every permission the role has.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changeAllow, changeDescription := cmd.Flags().Changed("allow"), cmd.Flags().Changed("description")
			if !changeAllow && !changeDescription {
				return fmt.Errorf("pass --allow or --description to change role %s", args[0])
			}
			permissions, err := parsePermissions(allow)
			if err != nil {
				return err
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			// UpdateRole replaces both, so what is not given is read first. The
			// read's etag makes the server refuse if the role changes in between.
			current, err := s.roles().GetRole(cmd.Context(), connect.NewRequest(&latchkeyv1.GetRoleRequest{Tenant: tenant, Role: args[0]}))
			if err != nil {
				return s.failed(err)
			}
			req := &latchkeyv1.UpdateRoleRequest{
				Tenant: tenant, Role: args[0],
				Description: current.Msg.GetRole().GetDescription(), Permissions: current.Msg.GetRole().GetPermissions(),
				Etag: current.Msg.GetRole().GetEtag(),
			}
			if changeDescription {
				req.Description = description
			}
			if changeAllow {
				req.Permissions = permissions
			}
			resp, err := s.roles().UpdateRole(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Updated role "+args[0], resp.Msg.GetRevision())
		},
	}
	cmd.Flags().StringArrayVar(&allow, "allow", nil, "Allow `KIND:ACTION`, repeated, replacing every permission")
	cmd.Flags().StringVar(&description, "description", "", "What the role is for, as `TEXT`")
	return cmd
}

func (a *cliApp) rolesDeleteCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "delete <role>",
		Short: "Delete a custom role",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			if ok, err := a.confirmDelete(force, fmt.Sprintf("Delete role %q?", args[0])); err != nil || !ok {
				return err
			}
			resp, err := s.roles().DeleteRole(cmd.Context(), connect.NewRequest(&latchkeyv1.DeleteRoleRequest{Tenant: tenant, Role: args[0]}))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Deleted role "+args[0], resp.Msg.GetRevision())
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Delete without confirmation")
	return cmd
}
