package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

// groupSources names where a group came from.
var groupSources = map[latchkeyv1.GroupSource]string{
	latchkeyv1.GroupSource_GROUP_SOURCE_MANUAL:    "Manual",
	latchkeyv1.GroupSource_GROUP_SOURCE_DIRECTORY: "Directory",
	latchkeyv1.GroupSource_GROUP_SOURCE_SCIM:      "SCIM",
	latchkeyv1.GroupSource_GROUP_SOURCE_BUILTIN:   "Built-in",
}

func (a *cliApp) groupsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "groups",
		Short: "Manage groups and their members",
		Long: `Manage groups and their members.

A group is named, or given by id when two groups share a name. Directory
groups are read only.`,
	}
	cmd.AddCommand(
		a.groupsListCommand(),
		a.groupsCreateCommand(),
		a.groupsRenameCommand(),
		a.groupsDeleteCommand(),
		a.groupsMembersCommand(),
		a.groupMembershipCommand("add", "Add members to a group", "Added", "to", addMembers),
		a.groupMembershipCommand("remove", "Remove members from a group", "Removed", "from", removeMembers),
	)
	return cmd
}

func (a *cliApp) groupsListCommand() *cobra.Command {
	var page pager
	var search string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List groups",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req := &latchkeyv1.ListGroupsRequest{Tenant: tenant, Search: search}
			if req.Pagination, err = page.request(); err != nil {
				return err
			}
			resp, err := s.groups().ListGroups(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			if len(resp.Msg.GetGroups()) == 0 {
				_, err := fmt.Fprintln(a.stdout, "No groups.")
				return err
			}
			rows := make([][]string, 0, len(resp.Msg.GetGroups()))
			for _, g := range resp.Msg.GetGroups() {
				rows = append(rows, []string{g.GetName(), dash(groupSources[g.GetSource()]), g.GetId()})
			}
			columns := []style.Column{
				{Title: "Name", Role: style.RolePrimary},
				{Title: "Source", Role: style.RoleSecondary},
				{Title: "ID", Role: style.RoleMuted},
			}
			title := style.New(a.stdout).Title("Groups of", tenant)
			return a.printPage(title, columns, rows, resp.Msg.GetPagination(), nextCommand(cmd, nil))
		},
	}
	cmd.Flags().StringVar(&search, "search", "", "Show groups whose name contains `TEXT`")
	page.addFlags(cmd, "groups")
	return cmd
}

func (a *cliApp) groupsCreateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "create <name>",
		Short: "Create a group",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req := &latchkeyv1.CreateGroupRequest{Tenant: tenant, Name: args[0]}
			resp, err := s.groups().CreateGroup(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Created group "+resp.Msg.GetGroup().GetName(), resp.Msg.GetRevision())
		},
	}
}

func (a *cliApp) groupsRenameCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "rename <group> <new-name>",
		Short: "Rename a group",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			group, err := resolveGroup(cmd.Context(), s, tenant, args[0])
			if err != nil {
				return err
			}
			req := &latchkeyv1.UpdateGroupRequest{Tenant: tenant, GroupId: group.GetId(), Name: args[1]}
			resp, err := s.groups().UpdateGroup(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote(fmt.Sprintf("Renamed group %s to %s", group.GetName(), resp.Msg.GetGroup().GetName()), resp.Msg.GetRevision())
		},
	}
}

func (a *cliApp) groupsDeleteCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "delete <group>",
		Short: "Delete a group and its bindings",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			group, err := resolveGroup(cmd.Context(), s, tenant, args[0])
			if err != nil {
				return err
			}
			if ok, err := a.confirmDelete(force, fmt.Sprintf("Delete group %q and its bindings?", group.GetName())); err != nil || !ok {
				return err
			}
			req := &latchkeyv1.DeleteGroupRequest{Tenant: tenant, GroupId: group.GetId()}
			resp, err := s.groups().DeleteGroup(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.wrote("Deleted group "+group.GetName(), resp.Msg.GetRevision())
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Delete without confirmation")
	return cmd
}

func (a *cliApp) groupsMembersCommand() *cobra.Command {
	var page pager
	cmd := &cobra.Command{
		Use:   "members <group>",
		Short: "List a group's members",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			req := &latchkeyv1.ListMembersRequest{Tenant: tenant}
			if req.Pagination, err = page.request(); err != nil {
				return err
			}
			group, err := resolveGroup(cmd.Context(), s, tenant, args[0])
			if err != nil {
				return err
			}
			req.GroupId = group.GetId()
			resp, err := s.groups().ListMembers(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			if len(resp.Msg.GetSubjects()) == 0 {
				_, err := fmt.Fprintf(a.stdout, "%s has no members.\n", group.GetName())
				return err
			}
			rows := make([][]string, 0, len(resp.Msg.GetSubjects()))
			for _, subject := range resp.Msg.GetSubjects() {
				rows = append(rows, []string{subjectText(subject)})
			}
			title := style.New(a.stdout).Title("Members of", group.GetName())
			columns := []style.Column{{Title: "Subject", Role: style.RolePrimary}}
			return a.printPage(title, columns, rows, resp.Msg.GetPagination(), nextCommand(cmd, args))
		},
	}
	page.addFlags(cmd, "members")
	return cmd
}

// membershipChange is a call that adds subjects to a group or removes
// them, returning the new revision.
type membershipChange func(ctx context.Context, s session, tenant, group string, subjects []*latchkeyv1.Subject) (uint64, error)

func addMembers(ctx context.Context, s session, tenant, group string, subjects []*latchkeyv1.Subject) (uint64, error) {
	resp, err := s.groups().AddMembers(ctx, connect.NewRequest(&latchkeyv1.AddMembersRequest{Tenant: tenant, GroupId: group, Subjects: subjects}))
	if err != nil {
		return 0, err
	}
	return resp.Msg.GetRevision(), nil
}

func removeMembers(ctx context.Context, s session, tenant, group string, subjects []*latchkeyv1.Subject) (uint64, error) {
	resp, err := s.groups().RemoveMembers(ctx, connect.NewRequest(&latchkeyv1.RemoveMembersRequest{Tenant: tenant, GroupId: group, Subjects: subjects}))
	if err != nil {
		return 0, err
	}
	return resp.Msg.GetRevision(), nil
}

// groupMembershipCommand makes the command that applies change, reported
// as "<done> N members <to> <group>".
func (a *cliApp) groupMembershipCommand(use, short, done, to string, change membershipChange) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <group> <subject>...",
		Short: short,
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			subjects := make([]*latchkeyv1.Subject, 0, len(args)-1)
			for _, arg := range args[1:] {
				subject, err := parseSubject(arg)
				if err != nil {
					return err
				}
				subjects = append(subjects, subject)
			}
			s, tenant, err := a.tenantSession()
			if err != nil {
				return err
			}
			group, err := resolveGroup(cmd.Context(), s, tenant, args[0])
			if err != nil {
				return err
			}
			revision, err := change(cmd.Context(), s, tenant, group.GetId(), subjects)
			if err != nil {
				return s.failed(err)
			}
			return a.wrote(fmt.Sprintf("%s %s %s %s", done, plural(len(subjects), "member"), to, group.GetName()), revision)
		},
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

var errNoGroup = errors.New("no group named")

// resolveGroup finds the group ref names, by name or by id. It searches by
// name first, then every group for an id, reading every page so a name two
// groups share is always seen twice.
func resolveGroup(ctx context.Context, s session, tenant, ref string) (*latchkeyv1.Group, error) {
	for _, search := range []string{ref, ""} {
		groups, err := listGroups(ctx, s, tenant, search)
		if err != nil {
			return nil, err
		}
		group, err := matchGroup(groups, ref)
		if !errors.Is(err, errNoGroup) {
			return group, err
		}
	}
	return nil, fmt.Errorf("%w %q", errNoGroup, ref)
}

// groupPageSize is how many groups listGroups reads a call, the most a page
// holds. Tests lower it.
var groupPageSize int32 = 1000

// listGroups reads every page of the tenant's groups matching search.
func listGroups(ctx context.Context, s session, tenant, search string) ([]*latchkeyv1.Group, error) {
	var groups []*latchkeyv1.Group
	req := &latchkeyv1.ListGroupsRequest{Tenant: tenant, Search: search, Pagination: &latchkeyv1.PaginationRequest{PageSize: groupPageSize}}
	for {
		resp, err := s.groups().ListGroups(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, s.failed(err)
		}
		groups = append(groups, resp.Msg.GetGroups()...)
		next := resp.Msg.GetPagination().GetNextCursor()
		if next == "" {
			return groups, nil
		}
		req.Pagination.Cursor = &next
	}
}

// matchGroup picks the group whose id or exact name is ref. A name two
// groups share is refused rather than guessed.
func matchGroup(groups []*latchkeyv1.Group, ref string) (*latchkeyv1.Group, error) {
	var named []*latchkeyv1.Group
	for _, g := range groups {
		if g.GetId() == ref {
			return g, nil
		}
		if g.GetName() == ref {
			named = append(named, g)
		}
	}
	switch len(named) {
	case 0:
		return nil, fmt.Errorf("%w %q", errNoGroup, ref)
	case 1:
		return named[0], nil
	}
	ids := make([]string, len(named))
	for i, g := range named {
		ids[i] = g.GetId()
	}
	return nil, fmt.Errorf("%d groups are named %q, so give one by id: %s", len(named), ref, strings.Join(ids, ", "))
}
