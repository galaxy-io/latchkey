package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/emptypb"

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
	case errors.Is(err, datastore.ErrInUse), errors.Is(err, datastore.ErrReadOnly), errors.Is(err, datastore.ErrLastAdmin):
		code = connect.CodeFailedPrecondition
	case errors.Is(err, datastore.ErrNotOwner):
		code = connect.CodePermissionDenied
	case errors.Is(err, datastore.ErrStale):
		code = connect.CodeAborted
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

// subjectOf reads a subject. It needs a type and an id: an empty id would
// match no binding of its own but still read through Everyone.
func subjectOf(s *latchkeyv1.Subject) (engine.Subject, error) {
	if s.GetId() == "" {
		return engine.Subject{}, errors.New("subject needs an id")
	}
	switch s.GetType() {
	case latchkeyv1.SubjectType_SUBJECT_TYPE_USER:
		return engine.Subject{Type: engine.User, ID: s.GetId()}, nil
	case latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE:
		return engine.Subject{Type: engine.Service, ID: s.GetId()}, nil
	default:
		return engine.Subject{}, fmt.Errorf("subject %q needs a type, user or service", s.GetId())
	}
}

// procedureOf names the RPC a handler is serving, for logs.
func procedureOf(ctx context.Context) string {
	if info, ok := connect.CallInfoForHandlerContext(ctx); ok {
		return info.Spec().Procedure
	}
	return ""
}

// checkRequestOf reads one check. The engine checks the kind, the action
// against it and the resource id.
func checkRequestOf(c *latchkeyv1.CheckRequest) (engine.Request, error) {
	subject, err := subjectOf(c.GetSubject())
	if err != nil {
		return engine.Request{}, err
	}
	action, ok := actionFromProto[c.GetAction()]
	if !ok {
		return engine.Request{}, fmt.Errorf("unknown action %s", c.GetAction())
	}
	req := engine.Request{
		Tenant:     c.GetTenant(),
		Subject:    subject,
		Kind:       c.GetKind(),
		Action:     action,
		ResourceID: c.GetResourceId(),
	}
	if c.GetActor() != nil {
		actor, err := subjectOf(c.GetActor())
		if err != nil {
			return engine.Request{}, fmt.Errorf("actor: %w", err)
		}
		req.Actor = &actor
	}
	return req, nil
}

func checkResponse(d engine.Decision) *latchkeyv1.CheckResponse {
	return &latchkeyv1.CheckResponse{
		Allowed:          d.Allowed,
		Revision:         d.Revision,
		BindingId:        d.BindingID,
		Reason:           latchkeyv1.DenyReason(d.Reason), //nolint:gosec // the engine's reasons match the proto's numbers
		InstanceRevision: d.InstanceRevision,
	}
}

// checkError maps the engine's errors, which mean a misconfigured product
// rather than a denied caller. A tenant or kind in the wrong state is
// FailedPrecondition, and a request the snapshot cannot match is
// InvalidArgument.
func checkError(err error) error {
	switch {
	case errors.Is(err, engine.ErrTenantNotProvisioned), errors.Is(err, engine.ErrKindRetired):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, engine.ErrUnknownKind), errors.Is(err, engine.ErrActionNotSupported), errors.Is(err, engine.ErrMissingResourceID):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		return connect.NewError(connect.CodeInternal, errors.New("internal error"))
	}
}

// explainResponse converts an explanation. The snapshot holds no creation
// metadata or display details, so those fields stay empty.
func explainResponse(subject engine.Subject, e engine.Explanation) *latchkeyv1.ExplainAccessResponse {
	resp := &latchkeyv1.ExplainAccessResponse{
		SubjectKnown:     e.Known,
		Subject:          &latchkeyv1.SubjectRecord{Subject: protoSubject(subject), Active: e.Active},
		GroupIds:         e.GroupIDs,
		Bindings:         make([]*latchkeyv1.EffectiveBinding, len(e.Bindings)),
		Revision:         e.Revision,
		InstanceRevision: e.InstanceRevision,
	}
	for i, eb := range e.Bindings {
		resp.Bindings[i] = &latchkeyv1.EffectiveBinding{Binding: protoBinding(eb.Binding, eb.Role.Name), ViaGroupId: eb.ViaGroupID}
	}
	return resp
}

func protoBinding(b engine.Binding, role string) *latchkeyv1.Binding {
	pb := &latchkeyv1.Binding{Id: b.ID, Role: role, Member: &latchkeyv1.Member{}, Scope: &latchkeyv1.Scope{}}
	switch b.MemberType {
	case engine.MemberGroup:
		pb.Member.Member = &latchkeyv1.Member_GroupId{GroupId: b.MemberID}
	case engine.MemberUser:
		pb.Member.Member = &latchkeyv1.Member_Subject{Subject: protoSubject(engine.Subject{Type: engine.User, ID: b.MemberID})}
	case engine.MemberService:
		pb.Member.Member = &latchkeyv1.Member_Subject{Subject: protoSubject(engine.Subject{Type: engine.Service, ID: b.MemberID})}
	}
	if b.TenantScoped() {
		pb.Scope.Scope = &latchkeyv1.Scope_Tenant{Tenant: &emptypb.Empty{}}
	} else {
		pb.Scope.Scope = &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: b.Kind, Id: b.ResourceID}}
	}
	return pb
}

func protoSubject(s engine.Subject) *latchkeyv1.Subject {
	t := latchkeyv1.SubjectType_SUBJECT_TYPE_USER
	if s.Type == engine.Service {
		t = latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE
	}
	return &latchkeyv1.Subject{Type: t, Id: s.ID}
}
