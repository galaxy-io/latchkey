package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// apiError turns a datastore error into the Connect error the caller sees.
// The store's own errors keep their text. Anything else is logged and
// returned as Internal without it.
func apiError(ctx context.Context, err error) error {
	var code connect.Code
	switch {
	case errors.Is(err, datastore.ErrInvalid):
		code = connect.CodeInvalidArgument
	case errors.Is(err, datastore.ErrNotFound), errors.Is(err, datastore.ErrTenantNotProvisioned):
		code = connect.CodeNotFound
	case errors.Is(err, datastore.ErrConflict):
		code = connect.CodeAlreadyExists
	case errors.Is(err, datastore.ErrInUse), errors.Is(err, datastore.ErrReadOnly):
		code = connect.CodeFailedPrecondition
	case errors.Is(err, context.Canceled):
		code = connect.CodeCanceled
	case errors.Is(err, context.DeadlineExceeded):
		code = connect.CodeDeadlineExceeded
	default:
		slog.ErrorContext(ctx, "request failed", "procedure", procedureOf(ctx), "caller", actor(ctx).ID, "error", err)
		return connect.NewError(connect.CodeInternal, errors.New("internal error"))
	}
	return connect.NewError(code, err)
}

// invalid is an InvalidArgument error for a request the server cannot read.
func invalid(err error) error { return connect.NewError(connect.CodeInvalidArgument, err) }

// actionFromProto maps the API's actions to the engine's.
var actionFromProto = map[latchkeyv1.Action]engine.Action{
	latchkeyv1.Action_ACTION_READ:   engine.Read,
	latchkeyv1.Action_ACTION_CREATE: engine.Create,
	latchkeyv1.Action_ACTION_UPDATE: engine.Update,
	latchkeyv1.Action_ACTION_DELETE: engine.Delete,
	latchkeyv1.Action_ACTION_INVOKE: engine.Invoke,
	latchkeyv1.Action_ACTION_USE:    engine.Use,
}

func actionsOf(in []latchkeyv1.Action) ([]engine.Action, error) {
	out := make([]engine.Action, len(in))
	for i, a := range in {
		action, ok := actionFromProto[a]
		if !ok {
			return nil, fmt.Errorf("unknown action %s", a)
		}
		out[i] = action
	}
	return out, nil
}

// actionToProto is actionFromProto reversed.
var actionToProto = func() map[engine.Action]latchkeyv1.Action {
	m := make(map[engine.Action]latchkeyv1.Action, len(actionFromProto))
	for p, a := range actionFromProto {
		m[a] = p
	}
	return m
}()

func protoActions(in []engine.Action) []latchkeyv1.Action {
	out := make([]latchkeyv1.Action, len(in))
	for i, a := range in {
		out[i] = actionToProto[a]
	}
	return out
}

func protoKind(k engine.Kind) *latchkeyv1.Kind {
	return &latchkeyv1.Kind{
		Name:           k.Name,
		Actions:        protoActions(k.Actions),
		AdminOnly:      k.AdminOnly,
		ResourceScoped: k.ResourceScoped,
		ParentKind:     k.ParentKind,
		Retired:        k.Retired,
		DisplayName:    k.DisplayName,
	}
}

// subjectOf reads a subject's type. The store checks the rest of it.
func subjectOf(s *latchkeyv1.Subject) (engine.Subject, error) {
	switch s.GetType() {
	case latchkeyv1.SubjectType_SUBJECT_TYPE_USER:
		return engine.Subject{Type: engine.User, ID: s.GetId()}, nil
	case latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE:
		return engine.Subject{Type: engine.Service, ID: s.GetId()}, nil
	default:
		return engine.Subject{}, fmt.Errorf("subject %q needs a type, user or service", s.GetId())
	}
}

// subjectsOf reads a list of subjects with subjectOf.
func subjectsOf(in []*latchkeyv1.Subject) ([]engine.Subject, error) {
	out := make([]engine.Subject, len(in))
	for i, s := range in {
		subject, err := subjectOf(s)
		if err != nil {
			return nil, err
		}
		out[i] = subject
	}
	return out, nil
}

var subjectTypeToProto = map[engine.SubjectType]latchkeyv1.SubjectType{
	engine.User:    latchkeyv1.SubjectType_SUBJECT_TYPE_USER,
	engine.Service: latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE,
}

func protoSubject(s engine.Subject) *latchkeyv1.Subject {
	return &latchkeyv1.Subject{Type: subjectTypeToProto[s.Type], Id: s.ID}
}

var subjectSourceToProto = map[engine.SubjectSource]latchkeyv1.SubjectSource{
	engine.SubjectJIT:       latchkeyv1.SubjectSource_SUBJECT_SOURCE_JIT,
	engine.SubjectManual:    latchkeyv1.SubjectSource_SUBJECT_SOURCE_MANUAL,
	engine.SubjectDirectory: latchkeyv1.SubjectSource_SUBJECT_SOURCE_DIRECTORY,
	engine.SubjectSCIM:      latchkeyv1.SubjectSource_SUBJECT_SOURCE_SCIM,
	engine.SubjectImport:    latchkeyv1.SubjectSource_SUBJECT_SOURCE_IMPORT,
}

func protoSubjectRecord(r engine.SubjectRecord) *latchkeyv1.SubjectRecord {
	return &latchkeyv1.SubjectRecord{
		Subject:     protoSubject(r.Subject),
		Source:      subjectSourceToProto[r.Source],
		Active:      r.Active,
		DisplayName: r.DisplayName,
		Email:       r.Email,
	}
}

var groupSourceToProto = map[engine.GroupSource]latchkeyv1.GroupSource{
	engine.GroupManual:    latchkeyv1.GroupSource_GROUP_SOURCE_MANUAL,
	engine.GroupDirectory: latchkeyv1.GroupSource_GROUP_SOURCE_DIRECTORY,
	engine.GroupSCIM:      latchkeyv1.GroupSource_GROUP_SOURCE_SCIM,
	engine.GroupBuiltin:   latchkeyv1.GroupSource_GROUP_SOURCE_BUILTIN,
}

func protoGroup(g engine.Group) *latchkeyv1.Group {
	return &latchkeyv1.Group{Id: g.ID, Name: g.Name, Source: groupSourceToProto[g.Source], ExternalId: g.ExternalID}
}

// memberOf reads a binding's member: a subject, or a group by id. The store
// checks the member exists.
func memberOf(m *latchkeyv1.Member) (engine.MemberType, string, error) {
	switch m.GetMember().(type) {
	case *latchkeyv1.Member_Subject:
		s, err := subjectOf(m.GetSubject())
		if err != nil {
			return "", "", err
		}
		return engine.MemberType(s.Type), s.ID, nil
	case *latchkeyv1.Member_GroupId:
		return engine.MemberGroup, m.GetGroupId(), nil
	default:
		return "", "", errors.New("member needs a subject or a group id")
	}
}

func protoMember(memberType engine.MemberType, id string) *latchkeyv1.Member {
	if memberType == engine.MemberGroup {
		return &latchkeyv1.Member{Member: &latchkeyv1.Member_GroupId{GroupId: id}}
	}
	return &latchkeyv1.Member{Member: &latchkeyv1.Member_Subject{
		Subject: protoSubject(engine.Subject{Type: engine.SubjectType(memberType), ID: id}),
	}}
}

// scopeOf reads a binding's scope as the kind and resource id the store
// takes, both empty for tenant scope. A scope must say which it is, so a
// missing scope never widens to the whole tenant, and a resource scope needs
// both its kind and its id for the same reason.
func scopeOf(sc *latchkeyv1.Scope) (kind, resourceID string, err error) {
	switch sc.GetScope().(type) {
	case *latchkeyv1.Scope_Tenant:
		return "", "", nil
	case *latchkeyv1.Scope_Resource:
		r := sc.GetResource()
		if r.GetKind() == "" || r.GetId() == "" {
			return "", "", errors.New("a resource scope needs a kind and an id")
		}
		return r.GetKind(), r.GetId(), nil
	default:
		return "", "", errors.New("scope needs tenant or a resource")
	}
}

func protoScope(kind, resourceID string) *latchkeyv1.Scope {
	if kind == "" && resourceID == "" {
		return &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Tenant{Tenant: &emptypb.Empty{}}}
	}
	return &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: kind, Id: resourceID}}}
}

// protoBinding converts a binding, named by its role's name.
func protoBinding(b engine.Binding, role string) *latchkeyv1.Binding {
	return &latchkeyv1.Binding{
		Id:        b.ID,
		Role:      role,
		Member:    protoMember(b.MemberType, b.MemberID),
		Scope:     protoScope(b.Kind, b.ResourceID),
		CreatedBy: b.CreatedBy,
		CreatedAt: timestamppb.New(b.CreatedAt),
	}
}

// procedureOf names the RPC a handler is serving, for logs.
func procedureOf(ctx context.Context) string {
	if info, ok := connect.CallInfoForHandlerContext(ctx); ok {
		return info.Spec().Procedure
	}
	return ""
}
