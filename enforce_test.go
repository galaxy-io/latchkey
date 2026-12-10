package latchkey

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// The enforcement tests serve enf.v1.Pipelines, whose methods take
// Latchkey's own CheckRequest and CheckBatchRequest, so real Connect
// handlers and clients can carry them with generated types:
//
//	CheckRequest       tenant, subject (a message), kind, resource_id: string
//	CheckBatchRequest  checks: repeated CheckRequest
const (
	pGet        = "/enf.v1.Pipelines/Get"        // read
	pUpdate     = "/enf.v1.Pipelines/Update"     // update resource_id
	pDelete     = "/enf.v1.Pipelines/Delete"     // delete resource_id
	pSignal     = "/enf.v1.Pipelines/Signal"     // invoke the run's pipeline
	pUpdateMany = "/enf.v1.Pipelines/UpdateMany" // update checks[].resource_id
	pCond       = "/enf.v1.Pipelines/Cond"       // update if subject is set, read unless
	pLogin      = "/enf.v1.Pipelines/Login"      // public
	pSession    = "/enf.v1.Pipelines/Session"    // authenticated
	pTail       = "/enf.v1.Pipelines/Tail"       // server stream, update resource_id
	pUpload     = "/enf.v1.Pipelines/Upload"     // client stream, create
	pUnknown    = "/enf.v1.Pipelines/Unknown"    // served but not registered
	pFlood      = "/enf.v1.Pipelines/Flood"      // server stream that ignores its context
	pChat       = "/enf.v1.Pipelines/Chat"       // bidirectional stream, read
)

func enforceRegistration(t *testing.T) *Registration {
	t.Helper()
	opts := func(r ...*latchkeyv1.Requirement) *descriptorpb.MethodOptions {
		o := &descriptorpb.MethodOptions{}
		proto.SetExtension(o, latchkeyv1.E_Requires, r)
		return o
	}
	flag := func(ext protoreflect.ExtensionType) *descriptorpb.MethodOptions {
		o := &descriptorpb.MethodOptions{}
		proto.SetExtension(o, ext, true)
		return o
	}
	const one, batch = ".latchkey.v1.CheckRequest", ".latchkey.v1.CheckBatchRequest"
	rpc := func(name, in string, o *descriptorpb.MethodOptions) *descriptorpb.MethodDescriptorProto {
		return &descriptorpb.MethodDescriptorProto{Name: proto.String(name), InputType: proto.String(in), OutputType: proto.String(".latchkey.v1.CheckResponse"), Options: o}
	}
	tail := rpc("Tail", one, opts(needs(update, "resource_id")))
	tail.ServerStreaming = proto.Bool(true)
	upload := rpc("Upload", one, opts(needs(create, "")))
	upload.ClientStreaming = proto.Bool(true)
	flood := rpc("Flood", one, opts(needs(update, "resource_id")))
	flood.ServerStreaming = proto.Bool(true)
	chat := rpc("Chat", one, opts(needs(read, "")))
	chat.ClientStreaming, chat.ServerStreaming = proto.Bool(true), proto.Bool(true)
	svc := &descriptorpb.ServiceDescriptorProto{
		Name: proto.String("Pipelines"),
		Options: func() *descriptorpb.ServiceOptions {
			o := &descriptorpb.ServiceOptions{}
			proto.SetExtension(o, latchkeyv1.E_Kind, []*latchkeyv1.Kind{
				scoped(kind("filament.pipeline", read, create, update, del, invoke)),
				child("filament.run", "filament.pipeline", read),
				kind("filament.setting", read, update, del),
			})
			return o
		}(),
		Method: []*descriptorpb.MethodDescriptorProto{
			rpc("Get", one, opts(needs(read, ""))),
			rpc("Update", one, opts(needs(update, "resource_id"))),
			rpc("Delete", one, opts(needs(del, "resource_id"), needsOn("filament.setting", del, "kind"))),
			rpc("Signal", one, opts(&latchkeyv1.Requirement{Action: invoke, IdField: "resource_id", ResolveParent: "filament.run"})),
			rpc("UpdateMany", batch, opts(needs(update, "checks[].resource_id"))),
			rpc("Cond", one, opts(
				&latchkeyv1.Requirement{Action: update, IdField: "resource_id", IfSet: "subject"},
				&latchkeyv1.Requirement{Action: read, UnlessSet: "subject"},
			)),
			rpc("Login", one, flag(latchkeyv1.E_Public)),
			rpc("Session", one, flag(latchkeyv1.E_Authenticated)),
			tail, upload, flood, chat,
		},
	}
	fdp := &descriptorpb.FileDescriptorProto{
		Name:       proto.String("enf/v1/" + t.Name() + ".proto"),
		Package:    proto.String("enf.v1"),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"latchkey/v1/authorization.proto"},
		Service:    []*descriptorpb.ServiceDescriptorProto{svc},
	}
	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRegistration("filament", "1.0.0", []protoreflect.ServiceDescriptor{fd.Services().Get(0)})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// fakeAuthorizer allows the checks in allowed, as kind/action/id, and
// records every batch.
type fakeAuthorizer struct {
	mu       sync.Mutex
	allowed  map[string]bool
	denied   string // a user every check of which is denied
	err      error
	reason   latchkeyv1.DenyReason // what a deny carries, NO_BINDING when unset
	block    bool                  // wait for the context to end
	short    bool                  // answer one result too few
	panics   bool
	empty    bool // answer nil, nil
	late     bool // allow everything, but only after the deadline
	revision uint64
	instance uint64
	denies   int // batches answered with a deny
	batches  [][]*latchkeyv1.CheckRequest
}

func newAuthorizer(allowed ...string) *fakeAuthorizer {
	a := &fakeAuthorizer{allowed: map[string]bool{}}
	for _, c := range allowed {
		a.allowed[c] = true
	}
	return a
}

func checkName(c *latchkeyv1.CheckRequest) string {
	return c.GetKind() + "/" + actionName(c.GetAction()) + "/" + c.GetResourceId()
}

func (a *fakeAuthorizer) CheckBatch(ctx context.Context, req *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error) {
	a.mu.Lock()
	a.batches = append(a.batches, req.Msg.GetChecks())
	err, block, short, panics, empty, late := a.err, a.block, a.short, a.panics, a.empty, a.late
	resp := &latchkeyv1.CheckBatchResponse{Revision: a.revision, InstanceRevision: a.instance}
	denied := false
	for _, c := range req.Msg.GetChecks() {
		allowed := a.allowed[checkName(c)] && c.GetSubject().GetId() != a.denied
		denied = denied || !allowed
		r := &latchkeyv1.CheckResponse{Allowed: allowed}
		if !allowed {
			r.Reason = latchkeyv1.DenyReason_DENY_REASON_NO_BINDING
			if a.reason != latchkeyv1.DenyReason_DENY_REASON_UNSPECIFIED {
				r.Reason = a.reason
			}
		}
		resp.Results = append(resp.Results, r)
	}
	if denied && err == nil && !block {
		a.denies++
	}
	a.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if late {
		<-ctx.Done()
		for _, r := range resp.Results {
			r.Allowed = true
		}
		return connect.NewResponse(resp), nil
	}
	if panics {
		panic("authorizer bug")
	}
	if empty {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if short {
		resp.Results = resp.Results[1:]
	}
	return connect.NewResponse(resp), nil
}

func (a *fakeAuthorizer) set(f func(a *fakeAuthorizer)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f(a)
}

func (a *fakeAuthorizer) calls() [][]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out [][]string
	for _, b := range a.batches {
		var names []string
		for _, c := range b {
			names = append(names, checkName(c))
		}
		out = append(out, names)
	}
	return out
}

type userKey struct{}

// testCaller is user:<X-User> in tenant acme, or no caller without the
// header. An X-User of typeless:<id> is a subject with no type.
func testCaller(ctx context.Context) (string, *latchkeyv1.Subject, bool) {
	u, _ := ctx.Value(userKey{}).(string)
	if u == "" {
		return "", nil, false
	}
	if id, ok := strings.CutPrefix(u, "typeless:"); ok {
		return "acme", &latchkeyv1.Subject{Id: id}, true
	}
	return "acme", &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: u}, true
}

// harness serves enf.v1.Pipelines behind an interceptor.
type harness struct {
	t        *testing.T
	ic       *Interceptor
	az       *fakeAuthorizer
	srv      *httptest.Server
	log      *bytes.Buffer
	logMu    sync.Mutex
	mu       sync.Mutex
	handled  []string // procedures whose handler saw the request
	fail     bool     // handlers return an error
	stream   chan struct{}
	uploaded int // messages Upload's handler received
}

func serve(t *testing.T, mode Mode, az Authorizer, opts ...InterceptorOption) *harness {
	t.Helper()
	reg := enforceRegistration(t)
	h := &harness{t: t, log: &bytes.Buffer{}, stream: make(chan struct{})}
	if f, ok := az.(*fakeAuthorizer); ok {
		h.az = f
	}
	reg.log = slog.New(slog.NewTextHandler(lockedWriter{&h.logMu, h.log}, nil))
	reg.sleep = func(ctx context.Context, _ time.Duration) bool { return ctx.Err() == nil }
	opts = append([]InterceptorOption{WithParentResolver("filament.run", func(_ context.Context, tenant, run string) (string, error) {
		switch run {
		case "run-1":
			return "pipe-" + tenant, nil
		case "run-empty":
			return "", nil
		}
		return "", errors.New("no such run")
	})}, opts...)
	ic, err := reg.Interceptor(mode, az, testCaller, opts...)
	if err != nil {
		t.Fatal(err)
	}
	h.ic = ic
	mux := http.NewServeMux()
	unary := func(p string) {
		mux.Handle(p, connect.NewUnaryHandler(p, func(_ context.Context, _ *connect.Request[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
			return h.done(p)
		}, ic.HandlerOption()))
	}
	for _, p := range []string{pGet, pUpdate, pDelete, pSignal, pCond, pLogin, pSession, pUnknown} {
		unary(p)
	}
	mux.Handle(pUpdateMany, connect.NewUnaryHandler(pUpdateMany, func(_ context.Context, _ *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
		return h.done(pUpdateMany)
	}, ic.HandlerOption()))
	mux.Handle(pTail, connect.NewServerStreamHandler(pTail, func(ctx context.Context, _ *connect.Request[latchkeyv1.CheckRequest], s *connect.ServerStream[latchkeyv1.CheckResponse]) error {
		h.mark(pTail)
		if err := s.Send(&latchkeyv1.CheckResponse{Allowed: true}); err != nil {
			return err
		}
		// A watch loop that ends cleanly when its context does.
		select {
		case <-ctx.Done():
		case <-h.stream:
		}
		return nil
	}, ic.HandlerOption()))
	mux.Handle(pFlood, connect.NewServerStreamHandler(pFlood, func(_ context.Context, _ *connect.Request[latchkeyv1.CheckRequest], s *connect.ServerStream[latchkeyv1.CheckResponse]) error {
		h.mark(pFlood)
		for range 10_000 {
			if err := s.Send(&latchkeyv1.CheckResponse{Allowed: true}); err != nil {
				return err
			}
			time.Sleep(time.Millisecond)
		}
		return nil
	}, ic.HandlerOption()))
	mux.Handle(pChat, connect.NewBidiStreamHandler(pChat, func(_ context.Context, s *connect.BidiStream[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse]) error {
		h.mark(pChat)
		return s.Send(&latchkeyv1.CheckResponse{Allowed: true})
	}, ic.HandlerOption()))
	mux.Handle(pUpload, connect.NewClientStreamHandler(pUpload, func(_ context.Context, s *connect.ClientStream[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
		h.mark(pUpload)
		for s.Receive() {
			h.mu.Lock()
			h.uploaded++
			h.mu.Unlock()
		}
		return connect.NewResponse(&latchkeyv1.CheckResponse{}), s.Err()
	}, ic.HandlerOption()))
	h.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, r.Header.Get("X-User"))))
	}))
	h.srv.EnableHTTP2 = true
	h.srv.StartTLS()
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) mark(p string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handled = append(h.handled, p)
}

func (h *harness) done(p string) (*connect.Response[latchkeyv1.CheckResponse], error) {
	h.mark(p)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fail {
		return nil, connect.NewError(connect.CodeInternal, errors.New("handler failed"))
	}
	return connect.NewResponse(&latchkeyv1.CheckResponse{Allowed: true}), nil
}

func (h *harness) ran(p string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.handled, p)
}

// call makes a unary call as user, or with no caller when user is empty.
func (h *harness) call(p, user string, msg *latchkeyv1.CheckRequest) error {
	c := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](h.srv.Client(), h.srv.URL+p)
	req := connect.NewRequest(msg)
	if user != "" {
		req.Header().Set("X-User", user)
	}
	_, err := c.CallUnary(h.t.Context(), req)
	return err
}

func (h *harness) callMany(user string, ids ...string) error {
	c := connect.NewClient[latchkeyv1.CheckBatchRequest, latchkeyv1.CheckResponse](h.srv.Client(), h.srv.URL+pUpdateMany)
	msg := &latchkeyv1.CheckBatchRequest{}
	for _, id := range ids {
		msg.Checks = append(msg.Checks, &latchkeyv1.CheckRequest{ResourceId: id})
	}
	req := connect.NewRequest(msg)
	req.Header().Set("X-User", user)
	_, err := c.CallUnary(h.t.Context(), req)
	return err
}

func (h *harness) logged() string {
	h.logMu.Lock()
	defer h.logMu.Unlock()
	return h.log.String()
}

func id(s string) *latchkeyv1.CheckRequest { return &latchkeyv1.CheckRequest{ResourceId: s} }

func wantCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	if want == 0 {
		if err != nil {
			t.Fatalf("err = %v, want none", err)
		}
		return
	}
	if got := connect.CodeOf(err); err == nil || got != want {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

// Each sentence of the Interceptor's contract, in remote mode.
func TestInterceptorEnforces(t *testing.T) {
	for _, tc := range []struct {
		name      string
		procedure string
		user      string
		msg       *latchkeyv1.CheckRequest
		allowed   []string
		want      connect.Code
		checks    [][]string // the batches the Authorizer saw
	}{
		{name: "unknown procedure", procedure: pUnknown, user: "alice", want: connect.CodePermissionDenied},
		{name: "public with no caller", procedure: pLogin},
		{name: "authenticated with no caller", procedure: pSession, want: connect.CodeUnauthenticated},
		{name: "authenticated", procedure: pSession, user: "alice"},
		{name: "a subject with no type", procedure: pSession, user: "typeless:user:alice", want: connect.CodeUnauthenticated},
		{name: "requires with no caller", procedure: pGet, want: connect.CodeUnauthenticated},
		{
			name: "tenant check allowed", procedure: pGet, user: "alice", allowed: []string{"filament.pipeline/read/"},
			checks: [][]string{{"filament.pipeline/read/"}},
		},
		{
			name: "resource check denied", procedure: pUpdate, user: "alice", msg: id("p1"), want: connect.CodePermissionDenied,
			checks: [][]string{{"filament.pipeline/update/p1"}},
		},
		{
			name: "resource check allowed", procedure: pUpdate, user: "alice", msg: id("p1"), allowed: []string{"filament.pipeline/update/p1"},
			checks: [][]string{{"filament.pipeline/update/p1"}},
		},
		{name: "empty id", procedure: pUpdate, user: "alice", msg: id(""), want: connect.CodeInvalidArgument},
		{
			name: "one of two checks denied", procedure: pDelete, user: "alice", msg: &latchkeyv1.CheckRequest{ResourceId: "p1", Kind: "s1"},
			allowed: []string{"filament.pipeline/delete/p1"}, want: connect.CodePermissionDenied,
			checks: [][]string{{"filament.pipeline/delete/p1", "filament.setting/delete/s1"}},
		},
		{
			name: "parent resolved", procedure: pSignal, user: "alice", msg: id("run-1"), allowed: []string{"filament.pipeline/invoke/pipe-acme"},
			checks: [][]string{{"filament.pipeline/invoke/pipe-acme"}},
		},
		{name: "parent resolver fails", procedure: pSignal, user: "alice", msg: id("run-2"), want: connect.CodePermissionDenied},
		{name: "parent resolver finds nothing", procedure: pSignal, user: "alice", msg: id("run-empty"), want: connect.CodePermissionDenied},
		{
			name: "if_set on a set message, even empty", procedure: pCond, user: "alice",
			msg: &latchkeyv1.CheckRequest{ResourceId: "p1", Subject: &latchkeyv1.Subject{}}, allowed: []string{"filament.pipeline/update/p1"},
			checks: [][]string{{"filament.pipeline/update/p1"}},
		},
		{
			name: "unless_set on an unset message", procedure: pCond, user: "alice", msg: id("p1"), allowed: []string{"filament.pipeline/read/"},
			checks: [][]string{{"filament.pipeline/read/"}},
		},
	} {
		for _, mode := range []Mode{ModeRemote, ModeEmbedded} {
			t.Run(tc.name+"/"+mode.String(), func(t *testing.T) {
				h := serve(t, mode, newAuthorizer(tc.allowed...))
				msg := tc.msg
				if msg == nil {
					msg = &latchkeyv1.CheckRequest{}
				}
				wantCode(t, h.call(tc.procedure, tc.user, msg), tc.want)
				if ran := h.ran(tc.procedure); ran != (tc.want == 0) {
					t.Errorf("the handler ran: %v", ran)
				}
				if got := h.az.calls(); !equalBatches(got, tc.checks) {
					t.Errorf("checks = %v, want %v", got, tc.checks)
				}
			})
		}
	}
}

func equalBatches(a, b [][]string) bool {
	return slices.EqualFunc(a, b, func(x, y []string) bool { return slices.Equal(x, y) })
}

// A list of ids is checked in one batch, each id once, and capped.
func TestInterceptorChecksAListOfIDs(t *testing.T) {
	h := serve(t, ModeRemote, newAuthorizer("filament.pipeline/update/a", "filament.pipeline/update/b"))
	wantCode(t, h.callMany("alice", "a", "b", "a"), 0)
	if got, want := h.az.calls(), [][]string{{"filament.pipeline/update/a", "filament.pipeline/update/b"}}; !equalBatches(got, want) {
		t.Errorf("checks = %v, want %v", got, want)
	}

	// An empty list names nothing to check, so it is denied.
	wantCode(t, h.callMany("alice"), connect.CodePermissionDenied)

	ids := make([]string, maxChecks+1)
	for i := range ids {
		ids[i] = fmt.Sprint("p", i)
	}
	wantCode(t, h.callMany("alice", ids...), connect.CodeInvalidArgument)
	wantCode(t, h.callMany("alice", ids[:maxChecks]...), connect.CodePermissionDenied) // asked, and denied
	if n := len(h.az.calls()); n != 2 {
		t.Errorf("%d batches, want 2: an oversized request never reaches the Authorizer", n)
	}
}

// Empty ids in a list are skipped, so a product still sees an unfinished
// list and can say what is missing. A list of only empty ids names nothing.
func TestInterceptorSkipsEmptyIDsInAList(t *testing.T) {
	h := serve(t, ModeRemote, newAuthorizer("filament.pipeline/update/a"))
	wantCode(t, h.callMany("alice", "", "a", ""), 0)
	wantCode(t, h.callMany("alice", "", ""), connect.CodePermissionDenied)
	if got, want := h.az.calls(), [][]string{{"filament.pipeline/update/a"}}; !equalBatches(got, want) {
		t.Errorf("checks = %v, want %v", got, want)
	}
}

// Every failure to ask denies.
func TestInterceptorFailsClosed(t *testing.T) {
	for name, f := range map[string]func(*fakeAuthorizer){
		"error":         func(a *fakeAuthorizer) { a.err = errors.New("down") },
		"timeout":       func(a *fakeAuthorizer) { a.block = true },
		"short results": func(a *fakeAuthorizer) { a.short = true },
		"panic":         func(a *fakeAuthorizer) { a.panics = true },
		"no answer":     func(a *fakeAuthorizer) { a.empty = true },
		"late allow":    func(a *fakeAuthorizer) { a.late = true },
	} {
		t.Run(name, func(t *testing.T) {
			az := newAuthorizer("filament.pipeline/update/p1")
			az.set(f)
			h := serve(t, ModeRemote, az, WithCheckTimeout(20*time.Millisecond))
			err := h.call(pUpdate, "alice", id("p1"))
			wantCode(t, err, connect.CodeUnavailable)
			if strings.Contains(err.Error(), "down") || strings.Contains(err.Error(), "results") {
				t.Errorf("the caller sees the cause: %v", err)
			}
			if h.ran(pUpdate) {
				t.Error("the handler ran")
			}
		})
	}
}

// Shadow mode checks and logs everything and allows everything.
func TestInterceptorShadow(t *testing.T) {
	h := serve(t, ModeShadow, newAuthorizer())
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	wantCode(t, h.call(pUpdate, "", id("p1")), 0)
	wantCode(t, h.call(pUnknown, "alice", id("p1")), 0)
	if !h.ran(pUpdate) || !h.ran(pUnknown) {
		t.Error("a handler did not run")
	}
	if got := len(h.az.calls()); got != 1 {
		t.Errorf("%d checks, want 1: the denied one", got)
	}
	log := h.logged()
	for _, want := range []string{"code=permission_denied", "code=unauthenticated", "Unknown is not annotated", "subject=user:alice"} {
		if !strings.Contains(log, want) {
			t.Errorf("the decision log has no %q:\n%s", want, log)
		}
	}
}

// Off mode needs no Authorizer or caller and checks nothing.
func TestInterceptorOff(t *testing.T) {
	h := serve(t, ModeOff, nil)
	wantCode(t, h.call(pUpdate, "", id("p1")), 0)
	wantCode(t, h.call(pUnknown, "", id("p1")), 0)
	if log := h.logged(); log != "" {
		t.Errorf("off mode logged %s", log)
	}
}

func TestInterceptorRefuses(t *testing.T) {
	reg := enforceRegistration(t)
	resolver := WithParentResolver("filament.run", func(context.Context, string, string) (string, error) { return "", nil })
	az := newAuthorizer()
	for name, tc := range map[string]struct {
		mode   Mode
		az     Authorizer
		caller CallerFunc
		opts   []InterceptorOption
		want   string
	}{
		"no resolver":                 {ModeRemote, az, testCaller, nil, "Signal: no parent resolver for filament.run"},
		"nil resolver":                {ModeRemote, az, testCaller, []InterceptorOption{WithParentResolver("filament.run", nil)}, "the parent resolver for filament.run is nil"},
		"no authorizer":               {ModeRemote, nil, testCaller, []InterceptorOption{resolver}, "no Authorizer"},
		"no caller":                   {ModeShadow, az, nil, []InterceptorOption{resolver}, "no CallerFunc"},
		"embedded with no authorizer": {ModeEmbedded, nil, testCaller, []InterceptorOption{resolver}, "no Authorizer"},
		"unknown mode":                {Mode(0), az, testCaller, []InterceptorOption{resolver}, "unknown mode"},
		"zero timeout":                {ModeRemote, az, testCaller, []InterceptorOption{resolver, WithCheckTimeout(0)}, "timeout"},
		"cache TTL too big":           {ModeRemote, az, testCaller, []InterceptorOption{resolver, WithDecisionCacheTTL(MaxDecisionCacheTTL + 1)}, "cache TTL"},
		"negative TTL":                {ModeRemote, az, testCaller, []InterceptorOption{resolver, WithDecisionCacheTTL(-1)}, "cache TTL"},
		"recheck too long":            {ModeRemote, az, testCaller, []InterceptorOption{resolver, WithRecheckInterval(MaxRecheckInterval + 1)}, "recheck interval"},
		"zero recheck":                {ModeRemote, az, testCaller, []InterceptorOption{resolver, WithRecheckInterval(0)}, "recheck interval"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := reg.Interceptor(tc.mode, tc.az, tc.caller, tc.opts...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
	if _, err := reg.Interceptor(ModeOff, nil, nil); err == nil {
		t.Error("off mode with a resolve_parent requirement and no resolver was accepted")
	}
	if _, err := reg.Interceptor(ModeOff, nil, nil, resolver); err != nil {
		t.Errorf("off mode needs no Authorizer or caller: %v", err)
	}
}
