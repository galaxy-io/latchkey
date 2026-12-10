package latchkey

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
)

// callCheckProcedure is CallCheckService's one method. Every Registration
// knows it as authenticated, so HandleCallCheck mounts it like any product
// service.
const callCheckProcedure = latchkeyv1connect.CallCheckServiceCheckCallsProcedure

// callCheckMethod is the compiled method every Registration adds for
// CallCheckService.
func callCheckMethod() *method {
	md := latchkeyv1.File_latchkey_v1_calls_proto.Services().ByName("CallCheckService").Methods().ByName("CheckCalls")
	return &method{procedure: callCheckProcedure, desc: md, access: accessAuthenticated}
}

// Call is one RPC the caller may make next: a procedure the Registration
// covers and the request it would send.
type Call struct {
	// Procedure is as Connect names it, /pkg.Service/Method.
	Procedure string
	// Request is the method's input message.
	Request proto.Message
}

// AllowedCalls reports, for each call in order, whether the interceptor
// would admit it, from the same annotations and without running any
// handler. A UI uses it to show only what the caller may do next, so it
// never disagrees with the server. A check a handler makes itself, with
// Allowed, is not part of the answer.
//
//   - public is true, and authenticated is true for any caller.
//   - requires reads the request as the interceptor does: if_set and
//     unless_set, ids by field path and parents. A call it would refuse for
//     its request is false: an empty id, a list that names nothing, a child
//     whose parent the resolver cannot find, or more than 1,000 checks.
//   - Every call's checks go to the Authorizer in one CheckBatch, each check
//     once, answered from one snapshot and never from the decision cache.
//     All the calls together may need at most 1,000 checks, counted before
//     any parent is resolved.
//   - In off and shadow mode every call is true without asking Latchkey,
//     since neither mode refuses a request.
//
// The calls are validated in every mode. Errors are Connect errors a handler
// can return as they are.
//   - InvalidArgument: more than 1,000 calls, a procedure the Registration
//     does not know, a missing request or one of another type, or, where
//     access is enforced, more than 1,000 checks in all.
//   - Unauthenticated: no caller, or a subject with no type, for any call
//     that is not public.
//   - Unavailable: the Authorizer failed, timed out or answered badly.
//
// No calls is no answers and no call to Latchkey.
func (ic *Interceptor) AllowedCalls(ctx context.Context, calls []Call) ([]bool, error) {
	plans, err := ic.validCalls(calls)
	if err != nil {
		return nil, err
	}
	enforced := ic.mode.enforces()
	if enforced {
		if err := ic.decideCalls(ctx, plans); err != nil {
			return nil, err
		}
	}
	allowed := make([]bool, len(plans))
	for i, p := range plans {
		allowed[i] = p.allowed || !enforced
	}
	return allowed, nil
}

// callPlan is one call as AllowedCalls answers it.
type callPlan struct {
	m       *method
	msg     protoreflect.Message
	todo    []pending // its checks before parents are resolved, for requires
	needs   []int     // indexes of its checks in the batch
	allowed bool
}

// validCalls checks every call and plans it, in order.
func (ic *Interceptor) validCalls(calls []Call) ([]callPlan, error) {
	if len(calls) > maxChecks {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: more than %d calls", maxChecks))
	}
	plans := make([]callPlan, 0, len(calls))
	for i, c := range calls {
		m, err := ic.validCall(c)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: call %d: %w", i, err))
		}
		plans = append(plans, callPlan{m: m, msg: c.Request.ProtoReflect()})
	}
	return plans, nil
}

// decideCalls sets allowed on each plan where access is enforced.
func (ic *Interceptor) decideCalls(ctx context.Context, plans []callPlan) error {
	needsCaller, total := planCalls(plans)
	if total > maxChecks {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: the calls need more than %d checks", maxChecks))
	}
	if !needsCaller {
		return nil
	}
	tenant, subject, err := ic.callerOf(ctx)
	if err != nil {
		return err
	}
	return ic.askCalls(ctx, tenant, subject, plans)
}

// planCalls reads each requires call's checks without resolving any parent,
// so the resolver runs at most maxChecks times however the calls are built.
// public and authenticated calls are allowed. It reports whether any call
// needs a caller, and how many checks the calls need in all.
func planCalls(plans []callPlan) (needsCaller bool, total int) {
	for i := range plans {
		p := &plans[i]
		needsCaller = needsCaller || p.m.access != accessPublic
		if p.m.access != accessRequires {
			p.allowed = true
			continue
		}
		todo, err := plan(p.m, p.msg)
		if err != nil {
			continue // the interceptor would refuse it: false
		}
		p.todo = todo
		total += len(todo)
	}
	return needsCaller, total
}

// askCalls resolves each planned call's parents and asks for every call's
// checks in one batch, each check once. A call that names nothing to check,
// or whose parent cannot be resolved, stays false, as the interceptor would
// refuse it.
func (ic *Interceptor) askCalls(ctx context.Context, tenant string, subject *latchkeyv1.Subject, plans []callPlan) error {
	var asked []check
	index := map[check]int{}
	for i := range plans {
		p := &plans[i]
		if len(p.todo) == 0 {
			continue
		}
		checks, _, err := ic.resolveAll(ctx, tenant, p.todo)
		if err != nil {
			continue
		}
		for _, c := range checks {
			at, ok := index[c]
			if !ok {
				at = len(asked)
				index[c] = at
				asked = append(asked, c)
			}
			p.needs = append(p.needs, at)
		}
	}
	if len(asked) == 0 {
		return nil
	}
	resp, err := ic.askBatch(ctx, tenant, subject, asked)
	if err != nil {
		return err
	}
	if ic.cache != nil {
		ic.cache.seen(tenant, resp.GetRevision(), resp.GetInstanceRevision())
	}
	results := resp.GetResults()
	for i := range plans {
		p := &plans[i]
		if len(p.needs) == 0 {
			continue
		}
		p.allowed = true
		for _, j := range p.needs {
			p.allowed = p.allowed && results[j].GetAllowed()
		}
	}
	return nil
}

// validCall is c's compiled method, or why c cannot be answered. The
// request must use the method's own input descriptor, since the compiled
// field paths read only messages of that descriptor.
func (ic *Interceptor) validCall(c Call) (*method, error) {
	m, ok := ic.methods[c.Procedure]
	switch {
	case !ok:
		return nil, fmt.Errorf("%s is not registered", c.Procedure)
	case c.Request == nil:
		return nil, errors.New("no request")
	case c.Request.ProtoReflect().Descriptor() != m.desc.Input():
		return nil, fmt.Errorf("%s takes %s, not %s", c.Procedure, m.desc.Input().FullName(), c.Request.ProtoReflect().Descriptor().FullName())
	}
	return m, nil
}

// HandleCallCheck mounts CallCheckService on mux behind ic, as Handle mounts
// a product service, so a UI can ask what its caller may do next. Every
// caller may call it, and it answers for that caller only. opts are the
// product's own handler options, such as its authentication.
func HandleCallCheck(mux Mux, ic *Interceptor, opts ...connect.HandlerOption) error {
	return Handle(mux, ic, latchkeyv1connect.NewCallCheckServiceHandler, callCheckService{ic: ic}, opts...)
}

// callCheckService serves CallCheckService through ic.AllowedCalls.
type callCheckService struct {
	ic *Interceptor
}

var _ latchkeyv1connect.CallCheckServiceHandler = callCheckService{}

// CheckCalls decodes each call's request against its method's input and
// answers with AllowedCalls.
func (s callCheckService) CheckCalls(ctx context.Context, req *connect.Request[latchkeyv1.CheckCallsRequest]) (*connect.Response[latchkeyv1.CheckCallsResponse], error) {
	in := req.Msg.GetCalls()
	if len(in) > maxChecks {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: more than %d calls", maxChecks))
	}
	calls := make([]Call, len(in))
	for i, c := range in {
		m, ok := s.ic.methods[c.GetProcedure()]
		if !ok {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: call %d: %s is not registered", i, c.GetProcedure()))
		}
		msg := dynamicpb.NewMessage(m.desc.Input())
		if err := proto.Unmarshal(c.GetRequest(), msg); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: call %d: the request is not a %s", i, m.desc.Input().FullName()))
		}
		calls[i] = Call{Procedure: c.GetProcedure(), Request: msg}
	}
	allowed, err := s.ic.AllowedCalls(ctx, calls)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&latchkeyv1.CheckCallsResponse{Allowed: allowed, Enforced: s.ic.mode.enforces()}), nil
}
