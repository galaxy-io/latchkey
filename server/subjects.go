package server

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// subjectService implements SubjectService: the users and services a
// tenant knows. Reads answer from the snapshot. Directory and SCIM subjects
// are read only here, which the store enforces.
type subjectService struct{ *Server }

var _ latchkeyv1connect.SubjectServiceHandler = subjectService{}

func (s subjectService) AddSubject(ctx context.Context, req *connect.Request[latchkeyv1.AddSubjectRequest]) (*connect.Response[latchkeyv1.AddSubjectResponse], error) {
	subject, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	spec := datastore.SubjectSpec{Subject: subject, DisplayName: req.Msg.GetDisplayName(), Email: req.Msg.GetEmail()}
	var added datastore.Subject
	rev, err := s.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		added, err = tx.AddSubject(ctx, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.AddSubjectResponse{Subject: protoSubjectRecord(added.SubjectRecord), Revision: rev}), nil
}

func (s subjectService) GetSubject(_ context.Context, req *connect.Request[latchkeyv1.GetSubjectRequest]) (*connect.Response[latchkeyv1.GetSubjectResponse], error) {
	subject, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	tenant, err := tenantOf(s.snap.Current(), req.Msg.GetTenant())
	if err != nil {
		return nil, err
	}
	record, ok := tenant.Subjects[subject]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("subject %s", subject))
	}
	return connect.NewResponse(&latchkeyv1.GetSubjectResponse{Subject: protoSubjectRecord(record), Revision: tenant.Revision}), nil
}

// ListSubjects lists the tenant's subjects by display name, or id where a
// subject has none, ignoring case. A search matches any part of the id,
// display name or email, ignoring case.
func (s subjectService) ListSubjects(_ context.Context, req *connect.Request[latchkeyv1.ListSubjectsRequest]) (*connect.Response[latchkeyv1.ListSubjectsResponse], error) {
	tenant, err := tenantOf(s.snap.Current(), req.Msg.GetTenant())
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(req.Msg.GetSearch()))
	var records []engine.SubjectRecord
	for _, r := range tenant.Subjects {
		if search == "" || containsFold(search, r.Subject.ID, r.DisplayName, r.Email) {
			records = append(records, r)
		}
	}
	slices.SortFunc(records, func(a, b engine.SubjectRecord) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(cmp.Or(a.DisplayName, a.Subject.ID)), strings.ToLower(cmp.Or(b.DisplayName, b.Subject.ID))),
			compareSubjects(a.Subject, b.Subject),
		)
	})
	page, pagination, err := paginate(records, req.Msg.GetPagination())
	if err != nil {
		return nil, invalid(err)
	}
	out := make([]*latchkeyv1.SubjectRecord, len(page))
	for i, r := range page {
		out[i] = protoSubjectRecord(r)
	}
	return connect.NewResponse(&latchkeyv1.ListSubjectsResponse{Subjects: out, Pagination: pagination, Revision: tenant.Revision}), nil
}

func (s subjectService) SetSubjectActive(ctx context.Context, req *connect.Request[latchkeyv1.SetSubjectActiveRequest]) (*connect.Response[latchkeyv1.SetSubjectActiveResponse], error) {
	subject, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	var updated datastore.Subject
	rev, err := s.writeTenant(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		updated, err = tx.SetSubjectActive(ctx, subject, req.Msg.GetActive())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.SetSubjectActiveResponse{Subject: protoSubjectRecord(updated.SubjectRecord), Revision: rev}), nil
}

// containsFold reports whether any of fields holds search, which is already
// lower case.
func containsFold(search string, fields ...string) bool {
	return slices.ContainsFunc(fields, func(f string) bool { return strings.Contains(strings.ToLower(f), search) })
}

// compareSubjects orders subjects by type, then id.
func compareSubjects(a, b engine.Subject) int {
	return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.ID, b.ID))
}

// sortedSubjects returns subjects in compareSubjects order.
func sortedSubjects(subjects map[engine.Subject]bool) []engine.Subject {
	return slices.SortedFunc(maps.Keys(subjects), compareSubjects)
}
