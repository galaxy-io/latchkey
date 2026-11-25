package main

import (
	"fmt"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

func (a *cliApp) tenantsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tenants",
		Short: "Provision tenants (operators)",
	}
	var admin string
	ensure := &cobra.Command{
		Use:   "ensure <tenant>",
		Short: "Create a tenant if it does not exist, binding its first Admin",
		Long: `Create a tenant if it does not exist, binding its first Admin.

A tenant that exists is left alone, whatever --admin says.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			subject, err := parseSubject(admin)
			if err != nil {
				return err
			}
			req := &latchkeyv1.EnsureTenantRequest{Tenant: args[0], FirstAdmin: subject}
			s, err := a.session()
			if err != nil {
				return err
			}
			resp, err := s.tenants().EnsureTenant(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			if !resp.Msg.GetCreated() {
				return printSuccess(a.statusWriter(), fmt.Sprintf("Tenant %s already exists", args[0]))
			}
			return printSuccess(a.statusWriter(), fmt.Sprintf("Created tenant %s at revision %d", args[0], resp.Msg.GetRevision()))
		},
	}
	ensure.Flags().StringVar(&admin, "admin", "", "Bind `SUBJECT` (user:<id> or service:<id>) as the tenant's first Admin")
	// Required: the management API needs an Admin to add one, so a tenant
	// made without one could not be given one.
	_ = ensure.MarkFlagRequired("admin")
	cmd.AddCommand(ensure)
	return cmd
}
