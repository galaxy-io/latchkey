package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect"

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

// procedureOf names the RPC a handler is serving, for logs.
func procedureOf(ctx context.Context) string {
	if info, ok := connect.CallInfoForHandlerContext(ctx); ok {
		return info.Spec().Procedure
	}
	return ""
}
