package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// groupService implements GroupService: manual groups and their members.
// Reads answer from the snapshot and include Everyone and directory
// groups. Writes to those are read only, which the store enforces.
type groupService struct{ *Server }

var _ latchkeyv1connect.GroupServiceHandler = groupService{}

func (g groupService) CreateGroup(ctx context.Context, req *connect.Request[latchkeyv1.CreateGroupRequest]) (*connect.Response[latchkeyv1.CreateGroupResponse], error) {
	var group datastore.Group
	rev, err := g.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		var err error
		group, err = tx.CreateGroup(ctx, req.Msg.GetName())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.CreateGroupResponse{Group: protoGroup(group.Group), Revision: rev}), nil
}

// UpdateGroup renames a manual group.
func (g groupService) UpdateGroup(ctx context.Context, req *connect.Request[latchkeyv1.UpdateGroupRequest]) (*connect.Response[latchkeyv1.UpdateGroupResponse], error) {
	var group datastore.Group
	rev, err := g.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		var err error
		group, err = tx.RenameGroup(ctx, req.Msg.GetGroupId(), req.Msg.GetName())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.UpdateGroupResponse{Group: protoGroup(group.Group), Revision: rev}), nil
}

func (g groupService) DeleteGroup(ctx context.Context, req *connect.Request[latchkeyv1.DeleteGroupRequest]) (*connect.Response[latchkeyv1.DeleteGroupResponse], error) {
	rev, err := g.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.DeleteGroup(ctx, req.Msg.GetGroupId())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.DeleteGroupResponse{Revision: rev}), nil
}

// ListGroups lists Everyone first, then every other group by name,
// ignoring case. A search matches any part of the name, ignoring case.
func (g groupService) ListGroups(_ context.Context, req *connect.Request[latchkeyv1.ListGroupsRequest]) (*connect.Response[latchkeyv1.ListGroupsResponse], error) {
	tenant, err := tenantOf(g.snap.Current(), req.Msg.GetTenant())
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(req.Msg.GetSearch()))
	var groups []engine.Group
	for _, group := range tenant.Groups {
		if search == "" || containsFold(search, group.Name) {
			groups = append(groups, group)
		}
	}
	slices.SortFunc(groups, func(a, b engine.Group) int {
		if a.Builtin() != b.Builtin() {
			if a.Builtin() {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	page, pagination, err := paginate(groups, req.Msg.GetPagination())
	if err != nil {
		return nil, invalid(err)
	}
	out := make([]*latchkeyv1.Group, len(page))
	for i, group := range page {
		out[i] = protoGroup(group)
	}
	return connect.NewResponse(&latchkeyv1.ListGroupsResponse{Groups: out, Pagination: pagination, Revision: tenant.Revision}), nil
}

func (g groupService) AddMembers(ctx context.Context, req *connect.Request[latchkeyv1.AddMembersRequest]) (*connect.Response[latchkeyv1.AddMembersResponse], error) {
	subjects, err := subjectsOf(req.Msg.GetSubjects())
	if err != nil {
		return nil, invalid(err)
	}
	rev, err := g.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.AddMembers(ctx, req.Msg.GetGroupId(), subjects)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.AddMembersResponse{Revision: rev}), nil
}

func (g groupService) RemoveMembers(ctx context.Context, req *connect.Request[latchkeyv1.RemoveMembersRequest]) (*connect.Response[latchkeyv1.RemoveMembersResponse], error) {
	subjects, err := subjectsOf(req.Msg.GetSubjects())
	if err != nil {
		return nil, invalid(err)
	}
	rev, err := g.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.RemoveMembers(ctx, req.Msg.GetGroupId(), subjects)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.RemoveMembersResponse{Revision: rev}), nil
}

// ListMembers lists a group's members by type, then id. Everyone is
// computed, so its members are every active user the tenant knows.
func (g groupService) ListMembers(_ context.Context, req *connect.Request[latchkeyv1.ListMembersRequest]) (*connect.Response[latchkeyv1.ListMembersResponse], error) {
	tenant, err := tenantOf(g.snap.Current(), req.Msg.GetTenant())
	if err != nil {
		return nil, err
	}
	group, ok := groupWithID(tenant, req.Msg.GetGroupId())
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("group %q", req.Msg.GetGroupId()))
	}
	members := map[engine.Subject]bool{}
	if group.Builtin() {
		for s, r := range tenant.Subjects {
			if s.Type == engine.User && r.Active {
				members[s] = true
			}
		}
	} else {
		for s, groups := range tenant.Memberships {
			if slices.Contains(groups, group.ID) {
				members[s] = true
			}
		}
	}
	page, pagination, err := paginate(sortedSubjects(members), req.Msg.GetPagination())
	if err != nil {
		return nil, invalid(err)
	}
	out := make([]*latchkeyv1.Subject, len(page))
	for i, s := range page {
		out[i] = protoSubject(s)
	}
	return connect.NewResponse(&latchkeyv1.ListMembersResponse{Subjects: out, Pagination: pagination, Revision: tenant.Revision}), nil
}

// groupWithID finds a group by id in any spelling of the UUID, as the
// store accepts.
func groupWithID(tenant *engine.Tenant, id string) (engine.Group, bool) {
	u, err := uuid.Parse(id)
	if err != nil {
		return engine.Group{}, false
	}
	group, ok := tenant.Groups[u.String()]
	return group, ok
}
