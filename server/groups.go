package server

import (
	"context"
	"fmt"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// groupService implements GroupService. See management.go for who may call
// it. Directory groups and Everyone are read only, which the store enforces.
type groupService struct{ *Server }

var _ latchkeyv1connect.GroupServiceHandler = groupService{}

func (g groupService) ListGroups(ctx context.Context, req *connect.Request[latchkeyv1.ListGroupsRequest]) (*connect.Response[latchkeyv1.ListGroupsResponse], error) {
	page, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, err
	}
	var (
		groups []datastore.Group
		total  int
	)
	rev, err := g.readAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantReadTx) error {
		groups, total, err = tx.ListGroups(ctx, req.Msg.GetSearch(), page)
		return err
	})
	if err != nil {
		return nil, err
	}
	resp := &latchkeyv1.ListGroupsResponse{Pagination: pageResponse(page, len(groups), total), Revision: rev}
	for _, group := range groups {
		resp.Groups = append(resp.Groups, protoGroup(group))
	}
	return connect.NewResponse(resp), nil
}

func (g groupService) CreateGroup(ctx context.Context, req *connect.Request[latchkeyv1.CreateGroupRequest]) (*connect.Response[latchkeyv1.CreateGroupResponse], error) {
	var group datastore.Group
	rev, err := g.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		var err error
		group, err = tx.CreateGroup(ctx, req.Msg.GetName())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.CreateGroupResponse{Group: protoGroup(group), Revision: rev}), nil
}

func (g groupService) UpdateGroup(ctx context.Context, req *connect.Request[latchkeyv1.UpdateGroupRequest]) (*connect.Response[latchkeyv1.UpdateGroupResponse], error) {
	var group datastore.Group
	rev, err := g.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		var err error
		group, err = tx.RenameGroup(ctx, req.Msg.GetGroupId(), req.Msg.GetName())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.UpdateGroupResponse{Group: protoGroup(group), Revision: rev}), nil
}

func (g groupService) DeleteGroup(ctx context.Context, req *connect.Request[latchkeyv1.DeleteGroupRequest]) (*connect.Response[latchkeyv1.DeleteGroupResponse], error) {
	rev, err := g.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.DeleteGroup(ctx, req.Msg.GetGroupId())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.DeleteGroupResponse{Revision: rev}), nil
}

func (g groupService) ListMembers(ctx context.Context, req *connect.Request[latchkeyv1.ListMembersRequest]) (*connect.Response[latchkeyv1.ListMembersResponse], error) {
	page, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, err
	}
	var (
		members []engine.Subject
		total   int
	)
	rev, err := g.readAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantReadTx) error {
		members, total, err = tx.ListMembers(ctx, req.Msg.GetGroupId(), page)
		return err
	})
	if err != nil {
		return nil, err
	}
	resp := &latchkeyv1.ListMembersResponse{Pagination: pageResponse(page, len(members), total), Revision: rev}
	for _, m := range members {
		resp.Subjects = append(resp.Subjects, protoSubject(m))
	}
	return connect.NewResponse(resp), nil
}

func (g groupService) AddMembers(ctx context.Context, req *connect.Request[latchkeyv1.AddMembersRequest]) (*connect.Response[latchkeyv1.AddMembersResponse], error) {
	subjects, err := subjectsOf(req.Msg.GetSubjects())
	if err != nil {
		return nil, err
	}
	rev, err := g.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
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
		return nil, err
	}
	rev, err := g.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		return tx.RemoveMembers(ctx, req.Msg.GetGroupId(), subjects)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.RemoveMembersResponse{Revision: rev}), nil
}

// maxMembersPerWrite caps one AddMembers or RemoveMembers, as maxBatch caps
// a CheckBatch, so one request cannot hold the tenant's lock for long.
const maxMembersPerWrite = 1000

var errTooManyMembers = fmt.Errorf("at most %d subjects per request", maxMembersPerWrite)

func subjectsOf(in []*latchkeyv1.Subject) ([]engine.Subject, error) {
	if len(in) > maxMembersPerWrite {
		return nil, invalid(errTooManyMembers)
	}
	out := make([]engine.Subject, 0, len(in))
	for _, s := range in {
		subject, err := subjectOf(s)
		if err != nil {
			return nil, invalid(err)
		}
		out = append(out, subject)
	}
	return out, nil
}

var groupSourceToProto = map[datastore.GroupSource]latchkeyv1.GroupSource{
	datastore.GroupManual:    latchkeyv1.GroupSource_GROUP_SOURCE_MANUAL,
	datastore.GroupDirectory: latchkeyv1.GroupSource_GROUP_SOURCE_DIRECTORY,
	datastore.GroupSCIM:      latchkeyv1.GroupSource_GROUP_SOURCE_SCIM,
	datastore.GroupBuiltin:   latchkeyv1.GroupSource_GROUP_SOURCE_BUILTIN,
}

func protoGroup(g datastore.Group) *latchkeyv1.Group {
	return &latchkeyv1.Group{Id: g.ID, Name: g.Name, Source: groupSourceToProto[g.Source], ExternalId: g.ExternalID}
}
