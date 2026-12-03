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

// directoryService implements DirectoryService. Its rule, directoryOwner,
// is the whole access decision, so the handlers check no caller of their
// own.
type directoryService struct{ *Server }

var _ latchkeyv1connect.DirectoryServiceHandler = directoryService{}

// directoryActor is the audit actor for directory sync, whichever service
// is the owner, so a tenant's log never names an internal service.
var directoryActor = datastore.Actor{ID: "directory"}

const (
	// maxDirectoryChanges caps one ApplyDirectoryChanges, as maxBatch caps
	// checks.
	maxDirectoryChanges = 1000
	// maxReplaceSubjects caps one ReplaceDirectoryGroupMembers. Both caps
	// bound how long a write holds the tenant's lock.
	maxReplaceSubjects = 10000
)

// directoryChange is one change, read and checked, ready to apply.
type directoryChange func(context.Context, datastore.DirectoryTx) (datastore.DirectoryOutcome, error)

func (d directoryService) ApplyDirectoryChanges(ctx context.Context, req *connect.Request[latchkeyv1.ApplyDirectoryChangesRequest]) (*connect.Response[latchkeyv1.ApplyDirectoryChangesResponse], error) {
	in := req.Msg.GetChanges()
	if len(in) == 0 || len(in) > maxDirectoryChanges {
		return nil, invalid(fmt.Errorf("send 1 to %d changes, not %d", maxDirectoryChanges, len(in)))
	}
	changes := make([]directoryChange, len(in))
	var refs datastore.DirectoryRefs
	for i, c := range in {
		var err error
		if changes[i], err = directoryChangeOf(c, &refs); err != nil {
			return nil, invalid(fmt.Errorf("changes[%d]: %w", i, err))
		}
	}
	resp := &latchkeyv1.ApplyDirectoryChangesResponse{}
	rev, err := d.writeDirectory(ctx, req.Msg.GetTenant(), func(tx datastore.DirectoryTx) error {
		// Read what the changes touch up front, so the batch costs a fixed
		// number of statements whatever its size.
		if err := tx.Load(ctx, refs); err != nil {
			return err
		}
		for i, c := range changes {
			outcome, err := c(ctx, tx)
			if err != nil {
				return fmt.Errorf("changes[%d]: %w", i, err)
			}
			switch outcome {
			case datastore.DirectoryApplied:
				resp.Applied++
			case datastore.DirectoryStale:
				resp.Stale++
			default:
				resp.Skipped++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	resp.Revision = rev
	return connect.NewResponse(resp), nil
}

func (d directoryService) ReplaceDirectoryGroupMembers(ctx context.Context, req *connect.Request[latchkeyv1.ReplaceDirectoryGroupMembersRequest]) (*connect.Response[latchkeyv1.ReplaceDirectoryGroupMembersResponse], error) {
	externalID, version := req.Msg.GetGroupExternalId(), req.Msg.GetSourceVersion()
	if err := checkGroupChange(externalID, version); err != nil {
		return nil, invalid(err)
	}
	in := req.Msg.GetSubjects()
	if len(in) > maxReplaceSubjects {
		return nil, invalid(fmt.Errorf("send at most %d subjects, not %d", maxReplaceSubjects, len(in)))
	}
	subjects := make([]engine.Subject, len(in))
	for i, s := range in {
		var err error
		if subjects[i], err = subjectOf(s); err != nil {
			return nil, invalid(fmt.Errorf("subjects[%d]: %w", i, err))
		}
	}
	resp := &latchkeyv1.ReplaceDirectoryGroupMembersResponse{}
	rev, err := d.writeDirectory(ctx, req.Msg.GetTenant(), func(tx datastore.DirectoryTx) error {
		added, removed, stale, err := tx.ReplaceMembers(ctx, externalID, subjects, version)
		resp.Added, resp.Removed, resp.Stale = uint32(added), uint32(removed), stale //nolint:gosec // counts of rows, far below 2^32
		return err
	})
	if err != nil {
		return nil, err
	}
	resp.Revision = rev
	return connect.NewResponse(resp), nil
}

// writeDirectory runs fn as one directory write to tenant. Once it commits,
// this replica's snapshot catches up to it, so a check sent here next sees
// it.
func (d directoryService) writeDirectory(ctx context.Context, tenant string, fn func(datastore.DirectoryTx) error) (uint64, error) {
	rev, err := d.store.WriteDirectory(ctx, tenant, directoryActor, fn)
	if err != nil {
		return 0, apiError(ctx, err)
	}
	d.reloadTenant(ctx, tenant, rev)
	return rev, nil
}

// directoryChangeOf reads one change and checks its shape and version, and
// adds what it touches to refs. The store checks again, so this only names
// a bad change before the write.
func directoryChangeOf(c *latchkeyv1.DirectoryChange, refs *datastore.DirectoryRefs) (directoryChange, error) {
	v := c.GetSourceVersion()
	if v < 1 {
		return nil, fmt.Errorf("source_version %d is below 1", v)
	}
	switch change := c.GetChange().(type) {
	case *latchkeyv1.DirectoryChange_UpsertSubject:
		rec := change.UpsertSubject
		s, err := directoryUserOf(rec.GetSubject())
		if err != nil {
			return nil, err
		}
		spec := datastore.SubjectSpec{Subject: s, DisplayName: rec.GetDisplayName(), Email: rec.GetEmail()}
		refs.Subjects = append(refs.Subjects, s)
		return func(ctx context.Context, tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.UpsertSubject(ctx, spec, rec.GetActive(), v)
		}, nil
	case *latchkeyv1.DirectoryChange_DeactivateSubject:
		s, err := directoryUserOf(change.DeactivateSubject)
		if err != nil {
			return nil, err
		}
		refs.Subjects = append(refs.Subjects, s)
		return func(ctx context.Context, tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.DeactivateSubject(ctx, s, v)
		}, nil
	case *latchkeyv1.DirectoryChange_UpsertGroup:
		externalID, name := change.UpsertGroup.GetExternalId(), change.UpsertGroup.GetName()
		if err := checkGroupChange(externalID, v); err != nil {
			return nil, err
		}
		if name == "" {
			return nil, errors.New("upsert_group needs a name")
		}
		refs.Groups = append(refs.Groups, externalID)
		return func(ctx context.Context, tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.UpsertGroup(ctx, externalID, name, v)
		}, nil
	case *latchkeyv1.DirectoryChange_DeleteGroup:
		externalID := change.DeleteGroup
		if err := checkGroupChange(externalID, v); err != nil {
			return nil, err
		}
		refs.Groups = append(refs.Groups, externalID)
		return func(ctx context.Context, tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.DeleteGroup(ctx, externalID, v)
		}, nil
	case *latchkeyv1.DirectoryChange_AddMember:
		externalID, s, err := memberChangeOf(change.AddMember, v)
		if err != nil {
			return nil, err
		}
		refs.Members = append(refs.Members, datastore.DirectoryMember{Group: externalID, Subject: s})
		return func(ctx context.Context, tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.AddMember(ctx, externalID, s, v)
		}, nil
	case *latchkeyv1.DirectoryChange_RemoveMember:
		externalID, s, err := memberChangeOf(change.RemoveMember, v)
		if err != nil {
			return nil, err
		}
		refs.Members = append(refs.Members, datastore.DirectoryMember{Group: externalID, Subject: s})
		return func(ctx context.Context, tx datastore.DirectoryTx) (datastore.DirectoryOutcome, error) {
			return tx.RemoveMember(ctx, externalID, s, v)
		}, nil
	default:
		return nil, errors.New("the change sets nothing")
	}
}

// directoryUserOf reads a subject the directory may write: a user.
func directoryUserOf(s *latchkeyv1.Subject) (engine.Subject, error) {
	subject, err := subjectOf(s)
	if err != nil {
		return engine.Subject{}, err
	}
	if subject.Type != engine.User {
		return engine.Subject{}, fmt.Errorf("directory subjects are users, not %s", subject)
	}
	return subject, nil
}

func memberChangeOf(m *latchkeyv1.GroupMemberChange, version int64) (string, engine.Subject, error) {
	if err := checkGroupChange(m.GetGroupExternalId(), version); err != nil {
		return "", engine.Subject{}, err
	}
	s, err := subjectOf(m.GetSubject())
	if err != nil {
		return "", engine.Subject{}, err
	}
	return m.GetGroupExternalId(), s, nil
}

func checkGroupChange(externalID string, version int64) error {
	if externalID == "" {
		return errors.New("a directory group needs an external id")
	}
	if version < 1 {
		return fmt.Errorf("source_version %d is below 1", version)
	}
	return nil
}
