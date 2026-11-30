package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/emptypb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

// memberArg is a binding's member as typed: a subject, or a group by name or
// id, which resolve turns into the API's member.
type memberArg struct {
	text    string
	subject *latchkeyv1.Subject
	group   string
}

// parseMember reads user:<id>, service:<id> or group:<name>.
func parseMember(text string) (memberArg, error) {
	if group, ok := strings.CutPrefix(text, "group:"); ok && group != "" {
		return memberArg{text: text, group: group}, nil
	}
	subject, err := parseSubject(text)
	if err != nil {
		return memberArg{}, fmt.Errorf("member %q must be user:<id>, service:<id> or group:<name>", text)
	}
	return memberArg{text: text, subject: subject}, nil
}

func (m memberArg) resolve(ctx context.Context, s session, tenant string) (*latchkeyv1.Member, error) {
	if m.subject != nil {
		return &latchkeyv1.Member{Member: &latchkeyv1.Member_Subject{Subject: m.subject}}, nil
	}
	group, err := resolveGroup(ctx, s, tenant, m.group)
	if err != nil {
		return nil, err
	}
	return &latchkeyv1.Member{Member: &latchkeyv1.Member_GroupId{GroupId: group.GetId()}}, nil
}

// parseScope reads an optional <kind> <id>. None is the whole tenant.
func parseScope(args []string) (*latchkeyv1.Scope, error) {
	switch len(args) {
	case 0:
		return &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Tenant{Tenant: &emptypb.Empty{}}}, nil
	case 2:
		return &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: args[0], Id: args[1]}}}, nil
	default:
		return nil, errors.New("a resource needs a kind and an id")
	}
}

// bindingText describes a binding as the commands name it.
func bindingText(role, member string, scope *latchkeyv1.Scope) string {
	return fmt.Sprintf("%s for %s on %s", role, member, scopeOn(scope))
}

// scopeOn names where a binding applies, in a sentence: the tenant, or one
// resource.
func scopeOn(scope *latchkeyv1.Scope) string {
	if scope.GetResource() != nil {
		return scopeText(scope)
	}
	return "the tenant"
}

// bindingArgs reads <role> <member> [<kind> <id>].
func bindingArgs(args []string) (role string, member memberArg, scope *latchkeyv1.Scope, err error) {
	// An empty role would list bindings of any role.
	if args[0] == "" {
		return "", memberArg{}, nil, errors.New("the role is empty")
	}
	if member, err = parseMember(args[1]); err != nil {
		return "", memberArg{}, nil, err
	}
	scope, err = parseScope(args[2:])
	return args[0], member, scope, err
}

func (a *cliApp) bindingsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bindings",
		Short: "Grant and revoke roles",
		Long: `Grant and revoke roles.

A binding gives a role to a member, user:<id>, service:<id> or
group:<name>, on the whole tenant or, with a kind and an id, on one
resource.`,
	}
	cmd.AddCommand(a.bindingsListCommand(), a.bindingsAddCommand(), a.bindingsRemoveCommand())
	return cmd
}

func (a *cliApp) bindingsListCommand() *cobra.Command {
	var page pager
	var member, role string
	cmd := &cobra.Command{
		Use:     "list [<kind> <id>]",
		Aliases: []string{"ls"},
		Short:   "List bindings, optionally on one resource",
		Args:    cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := &latchkeyv1.ListBindingsRequest{Role: role}
			var err error
			if len(args) > 0 {
				if req.Scope, err = parseScope(args); err != nil {
					return err
				}
			}
			var who memberArg
			if member != "" {
				if who, err = parseMember(member); err != nil {
					return err
				}
			}
			if req.Pagination, err = page.request(); err != nil {
				return err
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req.Tenant = tenant
			if member != "" {
				if req.Member, err = who.resolve(cmd.Context(), s, tenant); err != nil {
					return err
				}
			}
			resp, err := s.bindings().ListBindings(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			if len(resp.Msg.GetBindings()) == 0 {
				_, err := fmt.Fprintln(a.stdout, "No bindings.")
				return err
			}
			names := groupNames(cmd.Context(), s, tenant)
			rows := make([][]string, 0, len(resp.Msg.GetBindings()))
			for _, b := range resp.Msg.GetBindings() {
				rows = append(rows, []string{
					b.GetRole(), memberText(b.GetMember(), names), scopeText(b.GetScope()),
					dash(b.GetCreatedBy()), b.GetCreatedAt().AsTime().Local().Format("2006-01-02"),
				})
			}
			columns := []style.Column{
				{Title: "Role", Role: style.RolePrimary},
				{Title: "Member"},
				{Title: "Scope"},
				{Title: "Granted by", Role: style.RoleSecondary},
				{Title: "Granted", Role: style.RoleSecondary},
			}
			title := style.New(a.stdout).Title("Bindings in", tenant)
			return a.printPage(title, columns, rows, resp.Msg.GetPagination(), nextCommand(cmd, args))
		},
	}
	cmd.Flags().StringVar(&member, "member", "", "Show bindings of `MEMBER`, such as user:alice or group:platform")
	cmd.Flags().StringVar(&role, "role", "", "Show bindings of `ROLE`")
	page.addFlags(cmd, "bindings")
	return cmd
}

func (a *cliApp) bindingsAddCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "add <role> <member> [<kind> <id>]",
		Short:   "Give a role to a member, on the tenant or one resource",
		Example: "  latchkey bindings add editor group:platform filament.pipeline p1",
		Args:    cobra.RangeArgs(2, 4),
		RunE: func(cmd *cobra.Command, args []string) error {
			role, member, scope, err := bindingArgs(args)
			if err != nil {
				return err
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			resolved, err := member.resolve(cmd.Context(), s, tenant)
			if err != nil {
				return err
			}
			req := &latchkeyv1.CreateBindingRequest{Tenant: tenant, Role: role, Member: resolved, Scope: scope}
			resp, err := s.bindings().CreateBinding(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Added binding "+bindingText(role, member.text, scope), resp.Msg.GetRevision())
		},
	}
}

func (a *cliApp) bindingsRemoveCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "remove <role> <member> [<kind> <id>]",
		Short: "Take a role away from a member, named as it was given",
		Args:  cobra.RangeArgs(2, 4),
		RunE: func(cmd *cobra.Command, args []string) error {
			role, member, scope, err := bindingArgs(args)
			if err != nil {
				return err
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			resolved, err := member.resolve(cmd.Context(), s, tenant)
			if err != nil {
				return err
			}
			// A role, member and scope name at most one binding.
			found, err := s.bindings().ListBindings(cmd.Context(), connect.NewRequest(&latchkeyv1.ListBindingsRequest{
				Tenant: tenant, Role: role, Member: resolved, Scope: scope,
			}))
			if err != nil {
				return s.failed(err)
			}
			// The schema allows one binding per role, member and scope, so
			// this is none.
			if len(found.Msg.GetBindings()) != 1 {
				return fmt.Errorf("no binding gives %s to %s on %s", role, member.text, scopeOn(scope))
			}
			text := bindingText(role, member.text, scope)
			if ok, err := a.confirmDelete(force, "Remove binding "+text+"?"); err != nil || !ok {
				return err
			}
			req := &latchkeyv1.DeleteBindingRequest{Tenant: tenant, BindingId: found.Msg.GetBindings()[0].GetId()}
			resp, err := s.bindings().DeleteBinding(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Removed binding "+text, resp.Msg.GetRevision())
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Remove without confirmation")
	return cmd
}
