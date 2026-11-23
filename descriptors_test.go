package latchkey

import (
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// svc describes a test service. Methods take a test.v1.Req unless they name
// another input.
type svc struct {
	name      string
	kinds     []*latchkeyv1.Kind
	methods   []rpc
	newOption protowire.Number // an option this SDK has no type for, when set
}

type rpc struct {
	name          string
	input         string // a message in test.v1; Req by default
	requires      []*latchkeyv1.Requirement
	public        bool
	authenticated bool
	setPublic     bool             // set public to its value even when false
	newOption     protowire.Number // an option this SDK has no type for, when set
	clientStream  bool
	serverStream  bool
}

// The request messages every path test walks:
//
//	Req     id, pipeline_id, run_id, connection_id: string
//	        ids: repeated string, count: int32, graph: Graph,
//	        nodes: repeated Node, labels: map<string, string>
//	Graph   nodes: repeated Node
//	Node    connection_id: string, tags: repeated string
//	Empty
var messages = []*descriptorpb.DescriptorProto{
	{
		Name: proto.String("Req"),
		Field: []*descriptorpb.FieldDescriptorProto{
			field("id", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING, false, ""),
			field("pipeline_id", 2, descriptorpb.FieldDescriptorProto_TYPE_STRING, false, ""),
			field("run_id", 3, descriptorpb.FieldDescriptorProto_TYPE_STRING, false, ""),
			field("connection_id", 4, descriptorpb.FieldDescriptorProto_TYPE_STRING, false, ""),
			field("ids", 5, descriptorpb.FieldDescriptorProto_TYPE_STRING, true, ""),
			field("count", 6, descriptorpb.FieldDescriptorProto_TYPE_INT32, false, ""),
			field("graph", 7, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, false, ".test.v1.Graph"),
			field("nodes", 8, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, true, ".test.v1.Node"),
			field("labels", 9, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, true, ".test.v1.Req.LabelsEntry"),
		},
		NestedType: []*descriptorpb.DescriptorProto{{
			Name: proto.String("LabelsEntry"),
			Field: []*descriptorpb.FieldDescriptorProto{
				field("key", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING, false, ""),
				field("value", 2, descriptorpb.FieldDescriptorProto_TYPE_STRING, false, ""),
			},
			Options: &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)},
		}},
	},
	{
		Name:  proto.String("Graph"),
		Field: []*descriptorpb.FieldDescriptorProto{field("nodes", 1, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, true, ".test.v1.Node")},
	},
	{
		Name: proto.String("Node"),
		Field: []*descriptorpb.FieldDescriptorProto{
			field("connection_id", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING, false, ""),
			field("tags", 2, descriptorpb.FieldDescriptorProto_TYPE_STRING, true, ""),
		},
	},
	{Name: proto.String("Empty")},
}

func field(name string, num int32, typ descriptorpb.FieldDescriptorProto_Type, repeated bool, typeName string) *descriptorpb.FieldDescriptorProto {
	label := descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL
	if repeated {
		label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED
	}
	f := &descriptorpb.FieldDescriptorProto{Name: proto.String(name), Number: proto.Int32(num), Type: typ.Enum(), Label: label.Enum(), JsonName: proto.String(name)}
	if typeName != "" {
		f.TypeName = proto.String(typeName)
	}
	return f
}

// services builds one proto file holding the given services and returns
// their descriptors in order. The file goes through its wire form, so the
// Latchkey options are read back the way generated code reads them: as
// extensions resolved from the global registry.
func services(t *testing.T, specs ...svc) []protoreflect.ServiceDescriptor {
	t.Helper()
	return servicesIn(t, file{}, specs...)
}

// file is a test proto file's name and its (latchkey.v1.domain) option.
type file struct {
	name   string // suffixed to the test's name, so files in one test differ
	domain *latchkeyv1.Domain
	raw    []byte // file options this SDK has no type for, when set
}

// servicesIn is services in a file with the given options. Files in one test
// with different names hold different services, since each file is its own
// test.v1 package view and is not registered.
func servicesIn(t *testing.T, f file, specs ...svc) []protoreflect.ServiceDescriptor {
	t.Helper()
	fdp := &descriptorpb.FileDescriptorProto{
		Name:        proto.String("test/v1/" + t.Name() + f.name + ".proto"),
		Package:     proto.String("test.v1"),
		Syntax:      proto.String("proto3"),
		MessageType: messages,
		Options:     &descriptorpb.FileOptions{},
	}
	if f.domain != nil {
		proto.SetExtension(fdp.Options, latchkeyv1.E_Domain, f.domain)
	}
	if f.raw != nil {
		fdp.Options.ProtoReflect().SetUnknown(f.raw)
	}
	for _, s := range specs {
		sd := &descriptorpb.ServiceDescriptorProto{Name: proto.String(s.name), Options: &descriptorpb.ServiceOptions{}}
		if len(s.kinds) > 0 {
			proto.SetExtension(sd.Options, latchkeyv1.E_Kind, s.kinds)
		}
		if s.newOption != 0 {
			sd.Options.ProtoReflect().SetUnknown(optionField(s.newOption))
		}
		for _, m := range s.methods {
			in := m.input
			if in == "" {
				in = "Req"
			}
			md := &descriptorpb.MethodDescriptorProto{
				Name:       proto.String(m.name),
				InputType:  proto.String(".test.v1." + in),
				OutputType: proto.String(".test.v1.Empty"),
				Options:    &descriptorpb.MethodOptions{},
			}
			if m.clientStream {
				md.ClientStreaming = proto.Bool(true)
			}
			if m.serverStream {
				md.ServerStreaming = proto.Bool(true)
			}
			if len(m.requires) > 0 {
				proto.SetExtension(md.Options, latchkeyv1.E_Requires, m.requires)
			}
			if m.public || m.setPublic {
				proto.SetExtension(md.Options, latchkeyv1.E_Public, m.public)
			}
			if m.authenticated {
				proto.SetExtension(md.Options, latchkeyv1.E_Authenticated, true)
			}
			if m.newOption != 0 {
				md.Options.ProtoReflect().SetUnknown(optionField(m.newOption))
			}
			sd.Method = append(sd.Method, md)
		}
		fdp.Service = append(fdp.Service, sd)
	}

	wire, err := proto.Marshal(fdp)
	if err != nil {
		t.Fatal(err)
	}
	var parsed descriptorpb.FileDescriptorProto
	if err := (proto.UnmarshalOptions{Resolver: protoregistry.GlobalTypes}).Unmarshal(wire, &parsed); err != nil {
		t.Fatal(err)
	}
	fd, err := protodesc.NewFile(&parsed, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	var out []protoreflect.ServiceDescriptor
	for i := range fd.Services().Len() {
		out = append(out, fd.Services().Get(i))
	}
	return out
}

// optionField is an option encoded with no type to decode it, as a newer
// options.proto, or another library's, would leave it.
func optionField(n protowire.Number) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, n, protowire.VarintType), 1)
}

// withUnknownField adds field 99 to an annotation, as a newer options.proto
// than the SDK's would.
func withUnknownField[M proto.Message](m M) M {
	m.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 99, protowire.VarintType), 1))
	return m
}

// Shorthands for the annotations.

const (
	read   = latchkeyv1.Action_ACTION_READ
	create = latchkeyv1.Action_ACTION_CREATE
	update = latchkeyv1.Action_ACTION_UPDATE
	del    = latchkeyv1.Action_ACTION_DELETE
	invoke = latchkeyv1.Action_ACTION_INVOKE
	use    = latchkeyv1.Action_ACTION_USE
)

func kind(name string, actions ...latchkeyv1.Action) *latchkeyv1.Kind {
	return &latchkeyv1.Kind{Name: name, Actions: actions}
}

func child(name, parent string, actions ...latchkeyv1.Action) *latchkeyv1.Kind {
	return &latchkeyv1.Kind{Name: name, ParentKind: parent, Actions: actions}
}

func scoped(k *latchkeyv1.Kind) *latchkeyv1.Kind {
	k.ResourceScoped = true
	return k
}

func needs(action latchkeyv1.Action, idField string) *latchkeyv1.Requirement {
	return &latchkeyv1.Requirement{Action: action, IdField: idField}
}

func needsOn(kind string, action latchkeyv1.Action, idField string) *latchkeyv1.Requirement {
	return &latchkeyv1.Requirement{Kind: kind, Action: action, IdField: idField}
}

// ingestion is a valid service modelled on Filament's IngestionService in
// docs/pages/guides/usage/integrating.mdx, with the connection kind it uses
// declared by a second service.
func ingestion() []svc {
	return []svc{
		{
			name: "IngestionService",
			kinds: []*latchkeyv1.Kind{
				scoped(kind("filament.pipeline", read, create, update, del, invoke)),
				child("filament.run", "filament.pipeline", read),
			},
			methods: []rpc{
				{name: "GetPipeline", requires: []*latchkeyv1.Requirement{needs(read, "")}},
				{name: "CreatePipelineVersion", requires: []*latchkeyv1.Requirement{
					needs(update, "pipeline_id"),
					needsOn("filament.connection", use, "graph.nodes[].connection_id"),
				}},
				{name: "SignalRun", requires: []*latchkeyv1.Requirement{{
					Kind: "filament.pipeline", Action: invoke, IdField: "run_id", ResolveParent: "filament.run",
				}}},
				{name: "DiscoverResources", requires: []*latchkeyv1.Requirement{
					{Kind: "filament.connection", Action: use, IdField: "connection_id", IfSet: "connection_id"},
					{Kind: "filament.connection", Action: create, UnlessSet: "connection_id"},
				}},
			},
		},
		{
			name:  "ConnectionService",
			kinds: []*latchkeyv1.Kind{scoped(kind("filament.connection", read, create, update, del, use))},
			methods: []rpc{
				{name: "DeleteConnection", requires: []*latchkeyv1.Requirement{needs(del, "id")}},
			},
		},
		{
			name: "AuthService",
			methods: []rpc{
				{name: "SignIn", public: true},
				{name: "GetSession", authenticated: true},
			},
		},
	}
}
