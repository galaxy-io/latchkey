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

--admin takes effect when the tenant is created. For a tenant that exists
it takes effect only when the tenant has no Admin, such as after the
directory deactivated its last one, and only when an operator runs it. Then
the subject is bound as Admin. A tenant that has an Admin is left alone,
whatever --admin says.`,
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
			switch {
			case !resp.Msg.GetCreated() && resp.Msg.GetAdminBound():
				return printSuccess(a.statusWriter(), fmt.Sprintf("Bound %s as Admin of tenant %s at revision %d", admin, args[0], resp.Msg.GetRevision()))
			case !resp.Msg.GetCreated():
				return printSuccess(a.statusWriter(), fmt.Sprintf("Tenant %s already exists", args[0]))
			}
			return printSuccess(a.statusWriter(), fmt.Sprintf("Created tenant %s at revision %d", args[0], resp.Msg.GetRevision()))
		},
	}
	ensure.Flags().StringVar(&admin, "admin", "", "Bind `SUBJECT` (user:<id> or service:<id>) as the tenant's Admin")
	// Required: every management call needs an Admin, so a tenant is never
	// made without one.
	_ = ensure.MarkFlagRequired("admin")
	cmd.AddCommand(ensure)
	return cmd
}
