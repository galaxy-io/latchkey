package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
)

// subjectService implements SubjectService. See management.go for who may
// call it. Directory subjects are read only, which the store enforces.
type subjectService struct{ *Server }

var _ latchkeyv1connect.SubjectServiceHandler = subjectService{}

func (s subjectService) ListSubjects(ctx context.Context, req *connect.Request[latchkeyv1.ListSubjectsRequest]) (*connect.Response[latchkeyv1.ListSubjectsResponse], error) {
	page, err := pageOf(req.Msg.GetPagination())
	if err != nil {
		return nil, err
	}
	var (
		subjects []datastore.Subject
		total    int
	)
	rev, err := s.readAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantReadTx) error {
		subjects, total, err = tx.ListSubjects(ctx, req.Msg.GetSearch(), page)
		return err
	})
	if err != nil {
		return nil, err
	}
	resp := &latchkeyv1.ListSubjectsResponse{Pagination: pageResponse(page, len(subjects), total), Revision: rev}
	for _, subject := range subjects {
		resp.Subjects = append(resp.Subjects, protoSubjectRecord(subject))
	}
	return connect.NewResponse(resp), nil
}

func (s subjectService) GetSubject(ctx context.Context, req *connect.Request[latchkeyv1.GetSubjectRequest]) (*connect.Response[latchkeyv1.GetSubjectResponse], error) {
	who, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	var subject datastore.Subject
	rev, err := s.readAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantReadTx) error {
		subject, err = tx.GetSubject(ctx, who)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.GetSubjectResponse{Subject: protoSubjectRecord(subject), Revision: rev}), nil
}

func (s subjectService) AddSubject(ctx context.Context, req *connect.Request[latchkeyv1.AddSubjectRequest]) (*connect.Response[latchkeyv1.AddSubjectResponse], error) {
	who, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	var subject datastore.Subject
	rev, err := s.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		subject, err = tx.AddSubject(ctx, datastore.SubjectSpec{Subject: who, DisplayName: req.Msg.GetDisplayName(), Email: req.Msg.GetEmail()})
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.AddSubjectResponse{Subject: protoSubjectRecord(subject), Revision: rev}), nil
}

func (s subjectService) SetSubjectActive(ctx context.Context, req *connect.Request[latchkeyv1.SetSubjectActiveRequest]) (*connect.Response[latchkeyv1.SetSubjectActiveResponse], error) {
	who, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	var subject datastore.Subject
	rev, err := s.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		subject, err = tx.SetSubjectActive(ctx, who, req.Msg.GetActive())
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.SetSubjectActiveResponse{Subject: protoSubjectRecord(subject), Revision: rev}), nil
}

func (s subjectService) UpdateSubject(ctx context.Context, req *connect.Request[latchkeyv1.UpdateSubjectRequest]) (*connect.Response[latchkeyv1.UpdateSubjectResponse], error) {
	who, err := subjectOf(req.Msg.GetSubject())
	if err != nil {
		return nil, invalid(err)
	}
	if req.Msg.DisplayName == nil && req.Msg.Email == nil {
		return nil, invalid(errors.New("set display_name or email"))
	}
	var subject datastore.Subject
	rev, err := s.writeAsAdmin(ctx, req.Msg.GetTenant(), func(tx datastore.TenantTx) error {
		current, err := tx.GetSubject(ctx, who)
		if err != nil {
			return err
		}
		spec := datastore.SubjectSpec{Subject: who, DisplayName: current.DisplayName, Email: current.Email}
		if req.Msg.DisplayName != nil {
			spec.DisplayName = req.Msg.GetDisplayName()
		}
		if req.Msg.Email != nil {
			spec.Email = req.Msg.GetEmail()
		}
		subject, err = tx.UpdateSubject(ctx, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.UpdateSubjectResponse{Subject: protoSubjectRecord(subject), Revision: rev}), nil
}

var subjectSourceToProto = map[datastore.SubjectSource]latchkeyv1.SubjectSource{
	datastore.SubjectJIT:       latchkeyv1.SubjectSource_SUBJECT_SOURCE_JIT,
	datastore.SubjectManual:    latchkeyv1.SubjectSource_SUBJECT_SOURCE_MANUAL,
	datastore.SubjectDirectory: latchkeyv1.SubjectSource_SUBJECT_SOURCE_DIRECTORY,
	datastore.SubjectSCIM:      latchkeyv1.SubjectSource_SUBJECT_SOURCE_SCIM,
}

func protoSubjectRecord(s datastore.Subject) *latchkeyv1.SubjectRecord {
	return &latchkeyv1.SubjectRecord{
		Subject:     protoSubject(s.Subject),
		Source:      subjectSourceToProto[s.Source],
		Active:      s.Active,
		DisplayName: s.DisplayName,
		Email:       s.Email,
	}
}
