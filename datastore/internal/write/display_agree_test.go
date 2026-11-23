package write

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/galaxy-io/latchkey"
	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

var sdkFiles atomic.Int64

// sdkAccepts registers one service whose file has the given domain option
// and whose one kind has the given display name, and reports whether the SDK
// accepts them.
func sdkAccepts(t *testing.T, dom *latchkeyv1.Domain, kindDisplay string) bool {
	t.Helper()
	fdp := &descriptorpb.FileDescriptorProto{
		Name:    proto.String(fmt.Sprintf("agree/v1/f%d.proto", sdkFiles.Add(1))),
		Package: proto.String("agree.v1"),
		Syntax:  proto.String("proto3"),
		Options: &descriptorpb.FileOptions{},
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: proto.String("Req"),
			Field: []*descriptorpb.FieldDescriptorProto{{
				Name: proto.String("id"), Number: proto.Int32(1), JsonName: proto.String("id"),
				Type:  descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
				Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			}},
		}},
	}
	proto.SetExtension(fdp.Options, latchkeyv1.E_Domain, dom)
	sd := &descriptorpb.ServiceDescriptorProto{Name: proto.String("S"), Options: &descriptorpb.ServiceOptions{}}
	proto.SetExtension(sd.Options, latchkeyv1.E_Kind, []*latchkeyv1.Kind{{
		Name: "filament.thing", ResourceScoped: true, DisplayName: kindDisplay,
		Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_UPDATE},
	}})
	md := &descriptorpb.MethodDescriptorProto{
		Name: proto.String("M"), InputType: proto.String(".agree.v1.Req"), OutputType: proto.String(".agree.v1.Req"),
		Options: &descriptorpb.MethodOptions{},
	}
	proto.SetExtension(md.Options, latchkeyv1.E_Requires, []*latchkeyv1.Requirement{{Action: latchkeyv1.Action_ACTION_UPDATE, IdField: "id"}})
	sd.Method = append(sd.Method, md)
	fdp.Service = append(fdp.Service, sd)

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
	_, err = latchkey.NewRegistration("filament", "1.0.0", []protoreflect.ServiceDescriptor{fd.Services().Get(0)})
	return err == nil
}

// Proto strings are valid UTF-8, so invalid UTF-8 never reaches the SDK.
var displayNames = []struct {
	name string
	ok   bool
}{
	{"", true},
	{"Filament", true},
	{"Émile", true},
	{"日本語", true},
	{strings.Repeat("é", maxDisplayName), true},
	{strings.Repeat("é", maxDisplayName+1), false},
	{" Filament", false},
	{"Filament ", false},
	{"A\x00B", false},   // Cc
	{"A\u202eB", false}, // Cf, a right to left override
	{"A\u2028B", false}, // Zl
	{"A\u2029B", false}, // Zp
}

var logos = []struct {
	logo string
	ok   bool
}{
	{"", true},
	{"https://cdn.example.com/logo.svg", true},
	{"https://cdn.example.com:8443/a%20b?c=(d)#e", true},
	{"https://cdn.example.com/" + strings.Repeat("a", maxLogoURL-len("https://cdn.example.com/")), true},
	{"https://cdn.example.com/" + strings.Repeat("a", maxLogoURL), false},
	{"http://cdn.example.com/logo.svg", false},
	{"https://u:p@cdn.example.com/logo.svg", false},
	{"https:///logo.svg", false},
	{"//cdn.example.com/logo.svg", false},
	{"javascript:alert(1)", false},
	{"data:image/png;base64,cG5n", false},
	{"https://cdn.example.com/%zz", false},
	{"https://cdn.example.com/a b.svg", false},
	{`https://cdn.example.com/"><svg>`, false},
	{"https://cdn.example.com/é.svg", false},
}

// The server accepts exactly these display names and logos, and the SDK
// refuses at startup exactly what the server would refuse on every push.
func TestDisplayRules(t *testing.T) {
	for _, c := range displayNames {
		if server := checkDisplayName("domain filament", c.name) == nil; server != c.ok {
			t.Errorf("display name %q: the server accepts it: %v, want %v", c.name, server, c.ok)
		}
		if sdk := sdkAccepts(t, &latchkeyv1.Domain{Name: "filament", DisplayName: c.name}, ""); sdk != c.ok {
			t.Errorf("domain display name %q: the SDK accepts it: %v, want %v", c.name, sdk, c.ok)
		}
		if sdk := sdkAccepts(t, &latchkeyv1.Domain{Name: "filament"}, c.name); sdk != c.ok {
			t.Errorf("kind display name %q: the SDK accepts it: %v, want %v", c.name, sdk, c.ok)
		}
	}
	for _, c := range logos {
		if server := checkLogoURL("filament", c.logo) == nil; server != c.ok {
			t.Errorf("logo %.60q: the server accepts it: %v, want %v", c.logo, server, c.ok)
		}
		if sdk := sdkAccepts(t, &latchkeyv1.Domain{Name: "filament", LogoUrl: c.logo}, ""); sdk != c.ok {
			t.Errorf("logo %.60q: the SDK accepts it: %v, want %v", c.logo, sdk, c.ok)
		}
	}
}
