package server

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// directoryService implements DirectoryService: directory sync from the
// directory owner. Its writes are audited with the actor "directory".
type directoryService struct{ *Server }

var _ latchkeyv1connect.DirectoryServiceHandler = directoryService{}

// directoryChange is one change, read and ready to apply. It reports
// whether it changed anything.
type directoryChange func(ctx context.Context, tx datastore.DirectoryTx) (bool, error)

// ApplyDirectoryChanges reads every change before it writes any, so a
// malformed request changes nothing, then applies them in order in one
// write. A change the store refuses fails them all.
func (d directoryService) ApplyDirectoryChanges(ctx context.Context, req *connect.Request[latchkeyv1.ApplyDirectoryChangesRequest]) (*connect.Response[latchkeyv1.ApplyDirectoryChangesResponse], error) {
	changes := make([]directoryChange, len(req.Msg.GetChanges()))
	for i, c := range req.Msg.GetChanges() {
		change, err := directoryChangeOf(c)
		if err != nil {
			return nil, invalid(fmt.Errorf("change %d: %w", i, err))
		}
		changes[i] = change
	}
	var applied, skipped uint32
	rev, err := d.writeDirectory(ctx, req.Msg.GetTenant(), func(tx datastore.DirectoryTx) error {
		for _, change := range changes {
			changed, err := change(ctx, tx)
			if err != nil {
				return err
			}
			if changed {
				applied++
			} else {
				skipped++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.ApplyDirectoryChangesResponse{Applied: applied, Skipped: skipped, Revision: rev}), nil
}

func (d directoryService) ReplaceDirectoryGroupMembers(ctx context.Context, req *connect.Request[latchkeyv1.ReplaceDirectoryGroupMembersRequest]) (*connect.Response[latchkeyv1.ReplaceDirectoryGroupMembersResponse], error) {
	subjects, err := subjectsOf(req.Msg.GetSubjects())
	if err != nil {
		return nil, invalid(err)
	}
	var added, removed int
	rev, err := d.writeDirectory(ctx, req.Msg.GetTenant(), func(tx datastore.DirectoryTx) error {
		var err error
		added, removed, err = tx.ReplaceMembers(ctx, req.Msg.GetGroupExternalId(), subjects, req.Msg.GetSourceVersion())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.ReplaceDirectoryGroupMembersResponse{
		Added: uint32(added), Removed: uint32(removed), Revision: rev, //nolint:gosec // bounded by the request size
	}), nil
}

// writeDirectory runs a directory write and reloads the tenant, as
// writeTenant does for management writes.
func (s *Server) writeDirectory(ctx context.Context, tenant string, fn func(datastore.DirectoryTx) error) (uint64, error) {
	rev, err := s.store.WriteDirectory(ctx, tenant, directoryActor, fn)
	if err != nil {
		return 0, apiError(ctx, err)
	}
	s.reloadTenant(ctx, tenant, rev)
	return rev, nil
}

// directoryChangeOf reads one change. The store checks the rest of it.
func directoryChangeOf(c *latchkeyv1.DirectoryChange) (directoryChange, error) {
	v := c.GetSourceVersion()
	switch change := c.GetChange().(type) {
	case *latchkeyv1.DirectoryChange_UpsertSubject:
		r := change.UpsertSubject
		s, err := subjectOf(r.GetSubject())
		if err != nil {
			return nil, err
		}
		spec := datastore.SubjectSpec{Subject: s, DisplayName: r.GetDisplayName(), Email: r.GetEmail()}
		return func(ctx context.Context, tx datastore.DirectoryTx) (bool, error) {
			return tx.UpsertSubject(ctx, spec, r.GetActive(), v)
		}, nil
	case *latchkeyv1.DirectoryChange_DeactivateSubject:
		s, err := subjectOf(change.DeactivateSubject)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, tx datastore.DirectoryTx) (bool, error) {
			return tx.DeactivateSubject(ctx, s, v)
		}, nil
	case *latchkeyv1.DirectoryChange_UpsertGroup:
		g := change.UpsertGroup
		return func(ctx context.Context, tx datastore.DirectoryTx) (bool, error) {
			return tx.UpsertGroup(ctx, g.GetExternalId(), g.GetName(), v)
		}, nil
	case *latchkeyv1.DirectoryChange_DeleteGroup:
		return func(ctx context.Context, tx datastore.DirectoryTx) (bool, error) {
			return tx.DeleteGroup(ctx, change.DeleteGroup, v)
		}, nil
	case *latchkeyv1.DirectoryChange_AddMember:
		group, s, err := memberChangeOf(change.AddMember)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, tx datastore.DirectoryTx) (bool, error) {
			return tx.AddMember(ctx, group, s, v)
		}, nil
	case *latchkeyv1.DirectoryChange_RemoveMember:
		group, s, err := memberChangeOf(change.RemoveMember)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, tx datastore.DirectoryTx) (bool, error) {
			return tx.RemoveMember(ctx, group, s, v)
		}, nil
	default:
		return nil, errors.New("no change set")
	}
}

func memberChangeOf(m *latchkeyv1.GroupMemberChange) (string, engine.Subject, error) {
	s, err := subjectOf(m.GetSubject())
	return m.GetGroupExternalId(), s, err
}
