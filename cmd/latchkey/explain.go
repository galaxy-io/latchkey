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

// actions reads an action as the CLI spells it.
var actions = map[string]latchkeyv1.Action{
	"read":   latchkeyv1.Action_ACTION_READ,
	"create": latchkeyv1.Action_ACTION_CREATE,
	"update": latchkeyv1.Action_ACTION_UPDATE,
	"delete": latchkeyv1.Action_ACTION_DELETE,
	"invoke": latchkeyv1.Action_ACTION_INVOKE,
	"use":    latchkeyv1.Action_ACTION_USE,
}

// denyReasons says why a check denied, in words.
var denyReasons = map[latchkeyv1.DenyReason]string{
	latchkeyv1.DenyReason_DENY_REASON_NO_BINDING:                "no binding allows it",
	latchkeyv1.DenyReason_DENY_REASON_SUBJECT_UNKNOWN:           "the subject is not known",
	latchkeyv1.DenyReason_DENY_REASON_SUBJECT_INACTIVE:          "the subject is deactivated",
	latchkeyv1.DenyReason_DENY_REASON_REVISION_TIMEOUT:          "the policy could not be brought up to date",
	latchkeyv1.DenyReason_DENY_REASON_IMPERSONATION_NOT_ALLOWED: "impersonation allows reads only",
	latchkeyv1.DenyReason_DENY_REASON_TENANT_NOT_PROVISIONED:    "the tenant is not provisioned",
	latchkeyv1.DenyReason_DENY_REASON_KIND_RETIRED:              "the kind is retired",
}

func (a *cliApp) explainCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "explain <subject> [<kind> <action> [<id>]]",
		Short: "Show why a subject can or cannot act",
		Long: `Show why a subject can or cannot act, in the context's tenant.

Lists the groups the subject is in and every binding that reaches it,
directly or through a group. With a kind and an action, and optionally a
resource id, it also gives the decision for that one check. A subject id
that matches nobody usually means the IdP's id differs from the one
directory sync stored.`,
		Example: "  latchkey explain user:alice filament.pipeline update p1",
		Args:    cobra.RangeArgs(1, 4),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := explainRequest(args)
			if err != nil {
				return err
			}
			s, err := a.session()
			if err != nil {
				return err
			}
			if req.Tenant, err = s.requireTenant(); err != nil {
				return err
			}
			resp, err := s.authorization().ExplainAccess(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return s.failed(err)
			}
			return a.printExplanation(req, resp.Msg, groupNames(cmd.Context(), s, req.GetTenant()))
		},
	}
}

// explainRequest reads explain's arguments, without the tenant.
func explainRequest(args []string) (*latchkeyv1.ExplainAccessRequest, error) {
	subject, err := parseSubject(args[0])
	if err != nil {
		return nil, err
	}
	req := &latchkeyv1.ExplainAccessRequest{Subject: subject}
	if len(args) == 1 {
		return req, nil
	}
	if len(args) == 2 {
		return nil, errors.New("a decision needs a kind and an action")
	}
	action, ok := actions[args[2]]
	if !ok {
		return nil, errors.New("action must be one of read, create, update, delete, invoke or use")
	}
	req.Kind, req.Action = args[1], action
	if len(args) == 4 {
		req.ResourceId = args[3]
	}
	return req, nil
}

// groupNames maps the tenant's group ids to names, for display only. It
// reads the first page, up to 1000 groups, and a caller who may not list
// groups, such as a user explaining themselves, sees ids instead.
func groupNames(ctx context.Context, s session, tenant string) map[string]string {
	resp, err := s.groups().ListGroups(ctx, connect.NewRequest(&latchkeyv1.ListGroupsRequest{Tenant: tenant}))
	if err != nil {
		return nil
	}
	names := make(map[string]string, len(resp.Msg.GetGroups()))
	for _, g := range resp.Msg.GetGroups() {
		names[g.GetId()] = g.GetName()
	}
	return names
}

func (a *cliApp) printExplanation(req *latchkeyv1.ExplainAccessRequest, e *latchkeyv1.ExplainAccessResponse, names map[string]string) error {
	p := style.New(a.stdout)
	who := subjectText(req.GetSubject())
	state := "known, active"
	switch {
	case !e.GetSubjectKnown():
		state = fmt.Sprintf("not known in %s, so check the id matches the one directory sync stored", req.GetTenant())
	case !e.GetSubject().GetActive():
		state = "known, deactivated"
	}
	groups := make([]string, 0, len(e.GetGroupIds()))
	for _, id := range e.GetGroupIds() {
		groups = append(groups, groupName(names, id))
	}
	lines := fmt.Sprintf("%s\n\n%s%s  %s\n%s%s  %s\n%s%s  %d\n\n", p.Title("Access of "+who+" in", req.GetTenant()),
		style.Indent, p.Label("Subject "), state,
		style.Indent, p.Label("Groups  "), dash(strings.Join(groups, ", ")),
		style.Indent, p.Label("Revision"), e.GetRevision())
	if _, err := fmt.Fprint(a.stdout, lines); err != nil {
		return err
	}
	bindings := e.GetBindings()
	if err := a.printBindings(p, who, bindings, names); err != nil {
		return err
	}
	if req.GetKind() == "" {
		return nil
	}
	return a.printDecision(p, req, e.GetDecision(), bindings, names)
}

func (a *cliApp) printBindings(p style.Painter, who string, bindings []*latchkeyv1.EffectiveBinding, names map[string]string) error {
	if len(bindings) == 0 {
		_, err := fmt.Fprintf(a.stdout, "%sNo bindings reach %s.\n", style.Indent, who)
		return err
	}
	rows := make([][]string, 0, len(bindings))
	for _, eb := range bindings {
		b := eb.GetBinding()
		rows = append(rows, []string{b.GetRole(), memberText(b.GetMember(), names), scopeText(b.GetScope())})
	}
	columns := []style.Column{{Title: "Role", Role: style.RolePrimary}, {Title: "Member"}, {Title: "Scope"}}
	_, err := fmt.Fprint(a.stdout, p.Grid(a.layout, columns, rows))
	return err
}

// printDecision says what the check decided and, when allowed, which of
// the listed bindings allowed it.
func (a *cliApp) printDecision(p style.Painter, req *latchkeyv1.ExplainAccessRequest, d *latchkeyv1.CheckResponse,
	bindings []*latchkeyv1.EffectiveBinding, names map[string]string,
) error {
	check := actionName(req.GetAction()) + " on " + req.GetKind()
	if req.GetResourceId() != "" {
		check += " " + req.GetResourceId()
	}
	line := p.Error("Denied") + ": " + check + ", " + dash(denyReasons[d.GetReason()]) + "."
	if d.GetAllowed() {
		by := "binding " + d.GetBindingId()
		for _, eb := range bindings {
			if b := eb.GetBinding(); b.GetId() == d.GetBindingId() {
				by = b.GetRole() + " for " + memberText(b.GetMember(), names)
			}
		}
		line = p.Success("Allowed") + ": " + check + ", by " + by + "."
	}
	_, err := fmt.Fprintf(a.stdout, "\n%s\n", line)
	return err
}

// actionName spells an action as the CLI reads it, such as read.
func actionName(action latchkeyv1.Action) string {
	return strings.TrimPrefix(strings.ToLower(action.String()), "action_")
}

func memberText(m *latchkeyv1.Member, names map[string]string) string {
	if id := m.GetGroupId(); id != "" {
		return "group:" + groupName(names, id)
	}
	return subjectText(m.GetSubject())
}

// groupName is the group's name, or its id when the name is not known.
func groupName(names map[string]string, id string) string {
	if name := names[id]; name != "" {
		return name
	}
	return id
}

func scopeText(s *latchkeyv1.Scope) string {
	if r := s.GetResource(); r != nil {
		return r.GetKind() + " " + r.GetId()
	}
	return "Tenant"
}
