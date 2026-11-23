package latchkeytest

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/galaxy-io/latchkey"
	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// probeFile registers lkt.v1 with Covered, annotated, and Uncovered, not,
// so AssertMuxCovered finds them among the linked services.
var probeFile = func() protoreflect.FileDescriptor {
	method := func(o *descriptorpb.MethodOptions) []*descriptorpb.MethodDescriptorProto {
		return []*descriptorpb.MethodDescriptorProto{{
			Name: proto.String("Get"), InputType: proto.String(".latchkey.v1.CheckRequest"),
			OutputType: proto.String(".latchkey.v1.CheckResponse"), Options: o,
		}}
	}
	covered := &descriptorpb.ServiceDescriptorProto{Name: proto.String("Covered"), Options: &descriptorpb.ServiceOptions{}}
	proto.SetExtension(covered.Options, latchkeyv1.E_Kind, []*latchkeyv1.Kind{{Name: "probe.thing", Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}}})
	opts := &descriptorpb.MethodOptions{}
	proto.SetExtension(opts, latchkeyv1.E_Requires, []*latchkeyv1.Requirement{{Action: latchkeyv1.Action_ACTION_READ}})
	covered.Method = method(opts)
	uncovered := &descriptorpb.ServiceDescriptorProto{Name: proto.String("Uncovered"), Method: method(nil)}
	chat := &descriptorpb.ServiceDescriptorProto{Name: proto.String("Chat"), Method: method(nil)}
	chat.Method[0].ClientStreaming, chat.Method[0].ServerStreaming = proto.Bool(true), proto.Bool(true)
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: proto.String("lkt/v1/probe.proto"), Package: proto.String("lkt.v1"), Syntax: proto.String("proto3"),
		Dependency: []string{"latchkey/v1/authorization.proto"},
		Service:    []*descriptorpb.ServiceDescriptorProto{covered, uncovered, chat},
	}, protoregistry.GlobalFiles)
	if err != nil {
		panic(err)
	}
	if err := protoregistry.GlobalFiles.RegisterFile(fd); err != nil {
		panic(err)
	}
	return fd
}()

// recorder is a testing.TB that keeps what AssertMuxCovered reports.
type recorder struct {
	testing.TB
	errors []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func TestAssertMuxCovered(t *testing.T) {
	reg, err := latchkey.NewRegistration("probe", "1.0.0", []protoreflect.ServiceDescriptor{probeFile.Services().ByName("Covered")})
	if err != nil {
		t.Fatal(err)
	}
	ran := false
	mount := func(mux *http.ServeMux, procedure string) {
		mux.Handle(procedure, connect.NewUnaryHandler(procedure, func(context.Context, *connect.Request[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
			ran = true
			return connect.NewResponse(&latchkeyv1.CheckResponse{}), nil
		}))
	}

	covered := http.NewServeMux()
	// A catch-all, such as an SPA at /, answers every path but serves no
	// procedure.
	covered.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	mount(covered, "/lkt.v1.Covered/Get")
	r := &recorder{}
	AssertMuxCovered(r, covered, reg)
	if len(r.errors) != 0 {
		t.Errorf("a covered mux failed: %v", r.errors)
	}

	mount(covered, "/lkt.v1.Uncovered/Get")
	r = &recorder{}
	AssertMuxCovered(r, covered, reg)
	if len(r.errors) != 1 || !strings.Contains(r.errors[0], "lkt.v1.Uncovered/Get is mounted") {
		t.Errorf("errors = %v, want one naming lkt.v1.Uncovered/Get", r.errors)
	}
	r = &recorder{}
	AssertMuxCovered(r, covered, reg, "lkt.v1.Uncovered")
	if len(r.errors) != 0 {
		t.Errorf("an ignored service failed: %v", r.errors)
	}

	// A bidirectional stream is found too, though Connect refuses one over
	// HTTP/1 before it reads the content type.
	covered.Handle("/lkt.v1.Chat/Get", connect.NewBidiStreamHandler("/lkt.v1.Chat/Get", func(context.Context, *connect.BidiStream[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse]) error {
		ran = true
		return nil
	}))
	r = &recorder{}
	AssertMuxCovered(r, covered, reg, "lkt.v1.Uncovered")
	if len(r.errors) != 1 || !strings.Contains(r.errors[0], "lkt.v1.Chat/Get is mounted") {
		t.Errorf("errors = %v, want one naming lkt.v1.Chat/Get", r.errors)
	}
	if ran {
		t.Error("a probe ran a handler")
	}

	// Behind middleware that answers first, nothing looks mounted.
	r = &recorder{}
	AssertMuxCovered(r, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }), reg)
	if len(r.errors) != 1 || !strings.Contains(r.errors[0], "serves no Connect procedure") {
		t.Errorf("errors = %v, want one saying nothing was found", r.errors)
	}
}

func TestEngine(t *testing.T) {
	e := NewEngine()
	alice := &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "alice"}
	ask := func(kind string, action latchkeyv1.Action, id string) bool {
		t.Helper()
		resp, err := e.CheckBatch(t.Context(), connect.NewRequest(&latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{
			{Tenant: "acme", Subject: alice, Kind: kind, Action: action, ResourceId: id},
		}}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Msg.GetResults()[0].GetAllowed()
	}
	const read, update = latchkeyv1.Action_ACTION_READ, latchkeyv1.Action_ACTION_UPDATE
	if ask("acme.pipeline", read, "") {
		t.Error("a new Engine allowed something")
	}
	e.Grant("acme", "user:alice", "acme.pipeline", read, "")
	e.Grant("acme", "user:alice", "acme.pipeline", update, "p1")
	e.Grant("acme", "user:bob", "acme.pipeline", update, "")
	e.Grant("other", "user:alice", "acme.pipeline", update, "")
	for _, tc := range []struct {
		action latchkeyv1.Action
		id     string
		want   bool
	}{{read, "", true}, {update, "p1", true}, {update, "p2", false}} {
		if got := ask("acme.pipeline", tc.action, tc.id); got != tc.want {
			t.Errorf("%v %q = %v, want %v", tc.action, tc.id, got, tc.want)
		}
	}
	e.Grant("acme", "user:alice", "acme.pipeline", update, "")
	if !ask("acme.pipeline", update, "p2") {
		t.Error("a grant with no id did not cover every resource")
	}
	e.Revoke("acme", "user:alice", "acme.pipeline", update, "")
	if ask("acme.pipeline", update, "p2") {
		t.Error("Revoke left the grant")
	}

	if _, err := e.PurgeResource(t.Context(), connect.NewRequest(&latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: "acme.pipeline", ResourceId: "p1"})); err != nil {
		t.Fatal(err)
	}
	if ask("acme.pipeline", update, "p1") {
		t.Error("the purge left the resource's grant")
	}
	if got := e.Purged(); !slices.Equal(got, []Purge{{"acme", "acme.pipeline", "p1"}}) {
		t.Errorf("Purged = %v", got)
	}
	_, err := e.CheckBatch(t.Context(), connect.NewRequest(&latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{{Tenant: "acme", Subject: &latchkeyv1.Subject{Id: "x"}}}}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a subject with no type = %v", err)
	}
}
