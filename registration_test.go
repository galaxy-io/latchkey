package latchkey

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

func TestRegistrationOfAValidProduct(t *testing.T) {
	r, err := NewRegistration("filament", "1.4.0", services(t, ingestion()...))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/latchkey.v1.CallCheckService/CheckCalls",
		"/test.v1.AuthService/GetSession",
		"/test.v1.AuthService/SignIn",
		"/test.v1.ConnectionService/DeleteConnection",
		"/test.v1.IngestionService/CreatePipelineVersion",
		"/test.v1.IngestionService/DiscoverResources",
		"/test.v1.IngestionService/GetPipeline",
		"/test.v1.IngestionService/SignalRun",
	}
	if got := r.Procedures(); !slices.Equal(got, want) {
		t.Errorf("Procedures() = %v, want %v", got, want)
	}
	if r.Ready() {
		t.Error("Ready before any push")
	}
	if r.Domain() != "filament" {
		t.Errorf("Domain() = %q", r.Domain())
	}

	wantPush := &latchkeyv1.RegisterDomainRequest{
		Domain:  "filament",
		Version: "1.4.0",
		Kinds: []*latchkeyv1.Kind{
			scoped(kind("filament.connection", read, create, update, del, use)),
			scoped(kind("filament.pipeline", read, create, update, del, invoke)),
			child("filament.run", "filament.pipeline", read),
		},
	}
	if !proto.Equal(r.push, wantPush) {
		t.Errorf("push = %v, want %v", r.push, wantPush)
	}

	wantManifest(t, r)
}

// wantManifest checks the manifest is the whole push, as latchkey register
// -f reads it, in a form that does not vary between builds: indented by two
// spaces, with enums by name, ending in a newline.
func wantManifest(t *testing.T, r *Registration) {
	t.Helper()
	manifest, err := r.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	read := &latchkeyv1.RegisterDomainRequest{}
	if err := protojson.Unmarshal(manifest, read); err != nil || !proto.Equal(read, r.push) {
		t.Errorf("manifest reads back as %v, %v, want %v", read, err, r.push)
	}
	text := string(manifest)
	if !strings.HasPrefix(text, "{\n  \"domain\": \"filament\",\n  \"kinds\": [\n    {\n") || !strings.HasSuffix(text, "\n}\n") || !strings.Contains(text, `"ACTION_READ"`) {
		t.Errorf("manifest is not in its stable form:\n%s", text)
	}
}

func TestRegistrationCompilesThePlan(t *testing.T) {
	r, err := NewRegistration("filament", "1.0.0", services(t, ingestion()...))
	if err != nil {
		t.Fatal(err)
	}
	type plan struct {
		kind, id, parent, ifSet, unlessSet string
		action                             latchkeyv1.Action
	}
	raw := func(p *fieldPath) string {
		if p == nil {
			return ""
		}
		return p.raw
	}
	got := map[string][]plan{}
	for proc, m := range r.methods {
		for _, q := range m.requirements {
			got[proc] = append(got[proc], plan{q.kind, raw(q.id), q.resolveParent, raw(q.ifSet), raw(q.unlessSet), q.action})
		}
	}
	want := map[string][]plan{
		// The kind defaults to the service's first declared kind.
		"/test.v1.IngestionService/GetPipeline": {{kind: "filament.pipeline", action: read}},
		"/test.v1.IngestionService/CreatePipelineVersion": {
			{kind: "filament.pipeline", id: "pipeline_id", action: update},
			{kind: "filament.connection", id: "graph.nodes[].connection_id", action: use},
		},
		"/test.v1.IngestionService/SignalRun": {{kind: "filament.pipeline", id: "run_id", parent: "filament.run", action: invoke}},
		"/test.v1.IngestionService/DiscoverResources": {
			{kind: "filament.connection", id: "connection_id", ifSet: "connection_id", action: use},
			{kind: "filament.connection", unlessSet: "connection_id", action: create},
		},
		"/test.v1.ConnectionService/DeleteConnection": {{kind: "filament.connection", id: "id", action: del}},
	}
	for proc, w := range want {
		if !slices.Equal(got[proc], w) {
			t.Errorf("%s: plan %+v, want %+v", proc, got[proc], w)
		}
	}
	if a := r.methods["/test.v1.AuthService/SignIn"].access; a != accessPublic {
		t.Errorf("SignIn access = %v, want public", a)
	}
	if a := r.methods["/test.v1.AuthService/GetSession"].access; a != accessAuthenticated {
		t.Errorf("GetSession access = %v, want authenticated", a)
	}
	// Every product may mount CallCheckService, and any caller may call it.
	if a := r.methods[callCheckProcedure].access; a != accessAuthenticated {
		t.Errorf("CheckCalls access = %v, want authenticated", a)
	}

	// The repeated step expands, the others do not.
	steps := r.methods["/test.v1.IngestionService/CreatePipelineVersion"].requirements[1].id.steps
	var each []bool
	for _, s := range steps {
		each = append(each, s.each)
	}
	if !slices.Equal(each, []bool{false, true, false}) {
		t.Errorf("graph.nodes[].connection_id steps expand %v", each)
	}
}

func TestRegistrationAcceptsRepeats(t *testing.T) {
	specs := ingestion()
	// A second service declaring an identical kind, and the same service
	// passed twice, are both fine.
	specs = append(specs, svc{
		name:    "PipelineAdminService",
		kinds:   []*latchkeyv1.Kind{scoped(kind("pipeline", invoke, del, update, create, read, read))},
		methods: []rpc{{name: "Purge", requires: []*latchkeyv1.Requirement{needs(del, "id")}}},
	})
	descs := services(t, specs...)
	descs = append(descs, descs[0])
	r, err := NewRegistration("filament", "1.0.0", descs)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(r.push.GetKinds()); n != 3 {
		t.Errorf("pushed %d kinds, want 3", n)
	}
}

func TestRegistrationRetires(t *testing.T) {
	r, err := NewRegistration("filament", "1.0.0", services(t, ingestion()...),
		WithRetiredKinds("filament.stream", "filament.stream"),
		WithRetiredActions("filament.run", invoke, del, invoke),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.push.GetRetiredKinds(); !slices.Equal(got, []string{"filament.stream"}) {
		t.Errorf("retired kinds %v", got)
	}
	if got := r.push.GetRetiredActions()["filament.run"].GetActions(); !slices.Equal(got, []latchkeyv1.Action{del, invoke}) {
		t.Errorf("retired actions %v", got)
	}
	wantManifest(t, r)
}

// The options belong to the descriptor, which the whole process shares.
// Compiling must not reorder or change them.
func TestRegistrationLeavesTheDescriptorAlone(t *testing.T) {
	descs := services(t, svc{
		name:    "S",
		kinds:   []*latchkeyv1.Kind{kind("thing", update, read, read)},
		methods: []rpc{{name: "M", requires: []*latchkeyv1.Requirement{needs(read, "")}}},
	})
	if _, err := NewRegistration("filament", "1.0.0", descs); err != nil {
		t.Fatal(err)
	}
	got := serviceKinds(descs[0])[0].GetActions()
	if !slices.Equal(got, []latchkeyv1.Action{update, read, read}) {
		t.Errorf("descriptor actions changed to %v", got)
	}
}

// grandchildren is a service with a three-level chain, flow above job above
// step, holding m.
func grandchildren(m rpc) svc {
	return svc{
		name: "Flows",
		kinds: []*latchkeyv1.Kind{
			scoped(kind("flow", read, update)),
			child("job", "flow", read, update),
			child("step", "job", read, update),
		},
		methods: []rpc{m},
	}
}

// refusal is one way a product's annotations are wrong. Every case is
// otherwise valid, so the error names exactly what the case breaks.
type refusal struct {
	name    string
	domain  string // filament when empty
	version string // 1.0.0 when empty
	specs   []svc
	opts    []Option
	want    []string
}

// with puts one more service next to the valid ingestion services.
func with(s svc) []svc { return append(ingestion(), s) }

// method1 is the valid services plus one service holding the given method,
// whose first kind supports every action.
func method1(m rpc) []svc {
	return with(svc{name: "Extra", kinds: []*latchkeyv1.Kind{scoped(kind("extra", read, create, update, del, invoke, use))}, methods: []rpc{m}})
}

func req(r ...*latchkeyv1.Requirement) []*latchkeyv1.Requirement { return r }

var refusals = []refusal{
	// 1. Every method carries exactly one of requires, public or authenticated.
	{
		name: "no annotation", specs: method1(rpc{name: "M"}),
		want: []string{"/test.v1.Extra/M: has none of requires, public or authenticated"},
	},
	{
		name: "public false", specs: method1(rpc{name: "M", setPublic: true}),
		want: []string{"/test.v1.Extra/M: has none of requires, public or authenticated"},
	},
	{
		name: "requires and public", specs: method1(rpc{name: "M", public: true, requires: req(needs(read, ""))}),
		want: []string{"/test.v1.Extra/M: has more than one of requires, public and authenticated"},
	},
	{
		name: "public and authenticated", specs: method1(rpc{name: "M", public: true, authenticated: true}),
		want: []string{"/test.v1.Extra/M: has more than one"},
	},

	// 2. Annotations name kinds by their type alone, and kinds are declared
	// once.
	{
		name: "kind with its domain", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("filament.thing", read)}}),
		want: []string{`test.v1.S: kind "filament.thing" includes a domain, so write its type, "thing" (Latchkey adds filament.)`},
	},
	{
		name: "kind with another domain", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("acme.pipeline", read)}}),
		want: []string{`test.v1.S: kind "acme.pipeline" includes a domain, so write its type, "pipeline" (Latchkey adds filament.)`},
	},
	{
		name: "kind with uppercase type", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("Thing", read)}}),
		want: []string{`test.v1.S: kind "Thing" is not a lowercase type, such as "pipeline"`},
	},
	{
		name: "kind with a bad character", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("thing-one", read)}}),
		want: []string{`test.v1.S: kind "thing-one" is not a lowercase type, such as "pipeline"`},
	},
	{
		name: "parent kind with its domain", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("step", "filament.pipeline", read)}}),
		want: []string{`test.v1.S: parent kind "filament.pipeline" includes a domain, so write its type, "pipeline" (Latchkey adds filament.)`},
	},
	{
		name: "parent kind with another domain", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("step", "acme.pipeline", read)}}),
		want: []string{`test.v1.S: parent kind "acme.pipeline" includes a domain, so write its type, "pipeline" (Latchkey adds filament.)`},
	},
	{
		name: "parent kind with uppercase type", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("step", "Pipeline", read)}}),
		want: []string{`test.v1.S: parent kind "Pipeline" is not a lowercase type, such as "pipeline"`},
	},
	{
		name: "parent kind with a bad character", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("step", "pipe line", read)}}),
		want: []string{`test.v1.S: parent kind "pipe line" is not a lowercase type, such as "pipeline"`},
	},
	{
		name: "requirement kind with its domain", specs: method1(rpc{name: "M", requires: req(needsOn("filament.connection", read, ""))}),
		want: []string{`/test.v1.Extra/M: requirement kind "filament.connection" includes a domain, so write its type, "connection" (Latchkey adds filament.)`},
	},
	{
		name: "requirement kind with another domain", specs: method1(rpc{name: "M", requires: req(needsOn("acme.connection", read, ""))}),
		want: []string{`/test.v1.Extra/M: requirement kind "acme.connection" includes a domain, so write its type, "connection" (Latchkey adds filament.)`},
	},
	{
		name: "requirement kind with uppercase type", specs: method1(rpc{name: "M", requires: req(needsOn("Connection", read, ""))}),
		want: []string{`/test.v1.Extra/M: requirement kind "Connection" is not a lowercase type, such as "pipeline"`},
	},
	{
		name: "requirement kind with a bad character", specs: method1(rpc{name: "M", requires: req(needsOn("connection!", read, ""))}),
		want: []string{`/test.v1.Extra/M: requirement kind "connection!" is not a lowercase type, such as "pipeline"`},
	},
	{
		name: "resolve_parent with its domain", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "pipeline", Action: invoke, IdField: "run_id", ResolveParent: "filament.run"})}),
		want: []string{`/test.v1.Extra/M: resolve_parent "filament.run" includes a domain, so write its type, "run" (Latchkey adds filament.)`},
	},
	{
		name: "resolve_parent with another domain", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "pipeline", Action: invoke, IdField: "run_id", ResolveParent: "acme.run"})}),
		want: []string{`/test.v1.Extra/M: resolve_parent "acme.run" includes a domain, so write its type, "run" (Latchkey adds filament.)`},
	},
	{
		name: "kind and resolve_parent both with the domain", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("filament.step", "pipeline", read)}, methods: []rpc{{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "pipeline", Action: invoke, IdField: "id", ResolveParent: "filament.step"})}}}),
		want: []string{
			`test.v1.S: kind "filament.step" includes a domain, so write its type, "step" (Latchkey adds filament.)`,
			`/test.v1.S/M: resolve_parent "filament.step" includes a domain, so write its type, "step" (Latchkey adds filament.)`,
		},
	},
	{
		name: "resolve_parent with uppercase type", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "pipeline", Action: invoke, IdField: "run_id", ResolveParent: "Run"})}),
		want: []string{`/test.v1.Extra/M: resolve_parent "Run" is not a lowercase type, such as "pipeline"`},
	},
	{
		name: "resolve_parent with a bad character", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "pipeline", Action: invoke, IdField: "run_id", ResolveParent: "run/1"})}),
		want: []string{`/test.v1.Extra/M: resolve_parent "run/1" is not a lowercase type, such as "pipeline"`},
	},
	{
		name: "conflicting duplicate kind", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("pipeline", read)}}),
		want: []string{"test.v1.S: kind filament.pipeline is declared again with different attributes"},
	},
	{
		name: "kind without actions", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("thing")}}),
		want: []string{"kind filament.thing has no actions"},
	},
	{
		name: "kind with unspecified action", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("thing", latchkeyv1.Action_ACTION_UNSPECIFIED)}}),
		want: []string{"kind filament.thing has action ACTION_UNSPECIFIED, which is not in the vocabulary"},
	},
	{
		name: "kind with unknown action", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("thing", latchkeyv1.Action(99))}}),
		want: []string{"kind filament.thing has action 99, which is not in the vocabulary"},
	},
	{
		name: "kind marked retired", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{{Name: "thing", Actions: []latchkeyv1.Action{read}, Retired: true}}}),
		want: []string{"kind filament.thing sets retired"},
	},
	{
		name: "resource scoped child", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{scoped(child("step", "pipeline", read))}}),
		want: []string{"child kind filament.step cannot be resource scoped"},
	},
	{
		name: "own parent", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("step", "step", read)}}),
		want: []string{"kind filament.step is its own parent"},
	},
	{
		name: "undeclared parent", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("step", "stage", read)}}),
		want: []string{"kind filament.step has parent filament.stage, which no service declares"},
	},
	{
		name: "parent loop", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("a", "b", read), child("b", "a", read)}}),
		want: []string{"kind filament.a has a parent loop", "kind filament.b has a parent loop"},
	},

	{
		name: "requirement on a refused kind", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("thing")}, methods: []rpc{{name: "M", requires: req(needs(read, ""))}}}),
		want: []string{"kind filament.thing has no actions"},
	},
	{
		name: "resolve_parent of a refused kind", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{scoped(child("step", "pipeline", read))}, methods: []rpc{{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "pipeline", Action: invoke, IdField: "id", ResolveParent: "step"})}}}),
		want: []string{"child kind filament.step cannot be resource scoped"},
	},

	{
		name: "child of a refused parent", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{kind("p"), child("c", "p", read)}}),
		want: []string{"kind filament.p has no actions"},
	},
	{
		name: "unknown field on a kind", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{withUnknownField(kind("thing", read))}}),
		want: []string{`test.v1.S: kind "filament.thing" has fields this SDK does not know, so upgrade the SDK`},
	},

	// 3. A requirement without a kind needs a service kind to default to.
	{
		name: "no kind to default to", specs: with(svc{name: "S", methods: []rpc{{name: "M", requires: req(needs(read, ""))}}}),
		want: []string{"/test.v1.S/M: names no kind, and its service declares none to default to"},
	},

	// 4. A requirement names a declared kind and an action it supports.
	{
		name: "undeclared kind", specs: method1(rpc{name: "M", requires: req(needsOn("secret", read, ""))}),
		want: []string{"/test.v1.Extra/M: names kind filament.secret, which no service declares"},
	},
	{
		name: "unsupported action", specs: method1(rpc{name: "M", requires: req(needsOn("run", invoke, "run_id"))}),
		want: []string{"/test.v1.Extra/M: needs ACTION_INVOKE, which kind filament.run does not support"},
	},
	{
		name: "unspecified action", specs: method1(rpc{name: "M", requires: req(needs(latchkeyv1.Action_ACTION_UNSPECIFIED, ""))}),
		want: []string{"/test.v1.Extra/M: action ACTION_UNSPECIFIED is not in the vocabulary"},
	},

	{
		name: "resource action on a grandchild kind", specs: with(grandchildren(rpc{name: "M", requires: req(needsOn("step", update, "id"))})),
		want: []string{"/test.v1.Flows/M: checks ACTION_UPDATE on child kind filament.step directly (check flow with resolve_parent: step instead)"},
	},
	{
		name: "resource action on a child kind", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{child("step", "pipeline", read, invoke)}, methods: []rpc{{name: "M", requires: req(needs(invoke, "id"))}}}),
		want: []string{"/test.v1.S/M: checks ACTION_INVOKE on child kind filament.step directly (check pipeline with resolve_parent: step instead)"},
	},
	{
		name: "a newer Latchkey option on a method", specs: method1(rpc{name: "M", public: true, newOption: 50005}),
		want: []string{"/test.v1.Extra/M: has Latchkey option 50005, which this SDK does not know, so upgrade the SDK"},
	},
	{
		name: "a newer Latchkey option on a service", specs: with(svc{name: "S", kinds: []*latchkeyv1.Kind{scoped(kind("thing", read))}, methods: []rpc{{name: "M", public: true}}, newOption: 50099}),
		want: []string{"test.v1.S: has Latchkey option 50099, which this SDK does not know, so upgrade the SDK"},
	},
	{
		name: "unknown field on a requirement", specs: method1(rpc{name: "M", requires: req(withUnknownField(needs(read, "")))}),
		want: []string{"/test.v1.Extra/M: has fields this SDK does not know, so upgrade the SDK"},
	},

	// 5. Resource actions need an id_field; tenant actions take none.
	{
		name: "update without id", specs: method1(rpc{name: "M", requires: req(needs(update, ""))}),
		want: []string{"ACTION_UPDATE is checked on one resource, so it needs an id_field"},
	},
	{
		name: "delete without id", specs: method1(rpc{name: "M", requires: req(needs(del, ""))}),
		want: []string{"ACTION_DELETE is checked on one resource, so it needs an id_field"},
	},
	{
		name: "invoke without id", specs: method1(rpc{name: "M", requires: req(needs(invoke, ""))}),
		want: []string{"ACTION_INVOKE is checked on one resource, so it needs an id_field"},
	},
	{
		name: "use without id", specs: method1(rpc{name: "M", requires: req(needs(use, ""))}),
		want: []string{"ACTION_USE is checked on one resource, so it needs an id_field"},
	},
	{
		name: "read with id", specs: method1(rpc{name: "M", requires: req(needs(read, "id"))}),
		want: []string{"ACTION_READ is checked on the tenant, so it takes no id_field"},
	},
	{
		name: "create with id", specs: method1(rpc{name: "M", requires: req(needs(create, "id"))}),
		want: []string{"ACTION_CREATE is checked on the tenant, so it takes no id_field"},
	},

	// 6. Field paths exist and have the right shape.
	{
		name: "missing field", specs: method1(rpc{name: "M", requires: req(needs(update, "pipeline"))}),
		want: []string{`id_field "pipeline": test.v1.Req has no field pipeline`},
	},
	{
		name: "missing nested field", specs: method1(rpc{name: "M", requires: req(needs(update, "graph.edges[].id"))}),
		want: []string{`id_field "graph.edges[].id": test.v1.Graph has no field edges`},
	},
	{
		name: "[] on a singular field", specs: method1(rpc{name: "M", requires: req(needs(update, "id[]"))}),
		want: []string{`id_field "id[]": [] on id, which is not a list`},
	},
	{
		name: "[] on a map", specs: method1(rpc{name: "M", requires: req(needs(update, "labels[]"))}),
		want: []string{`id_field "labels[]": [] on labels, which is not a list`},
	},
	{
		name: "map without []", specs: method1(rpc{name: "M", requires: req(needs(update, "labels"))}),
		want: []string{`id_field "labels": labels is a map, which a path cannot enter`},
	},
	{
		name: "repeated without []", specs: method1(rpc{name: "M", requires: req(needs(update, "ids"))}),
		want: []string{`id_field "ids": ids is repeated, so it needs []`},
	},
	{
		name: "repeated message without []", specs: method1(rpc{name: "M", requires: req(needs(update, "nodes.connection_id"))}),
		want: []string{`id_field "nodes.connection_id": nodes is repeated, so it needs []`},
	},
	{
		name: "id not a string", specs: method1(rpc{name: "M", requires: req(needs(update, "count"))}),
		want: []string{`id_field "count": count is int32, not a string`},
	},
	{
		name: "id ends on a message", specs: method1(rpc{name: "M", requires: req(needs(update, "graph"))}),
		want: []string{`id_field "graph": graph is message, not a string`},
	},
	{
		name: "path through a scalar", specs: method1(rpc{name: "M", requires: req(needs(update, "count.id"))}),
		want: []string{`id_field "count.id": count is not a message, so it has no field id`},
	},
	{
		name: "empty segment", specs: method1(rpc{name: "M", requires: req(needs(update, "graph..id"))}),
		want: []string{`id_field "graph..id": test.v1.Graph has no field `},
	},
	{
		name: "missing if_set field", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Action: read, IfSet: "nope"})}),
		want: []string{`if_set "nope": test.v1.Req has no field nope`},
	},
	{
		name: "missing unless_set field", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Action: read, UnlessSet: "graph.nope"})}),
		want: []string{`unless_set "graph.nope": test.v1.Graph has no field nope`},
	},
	{
		name: "[] in if_set", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Action: read, IfSet: "nodes[].connection_id"})}),
		want: []string{`if_set "nodes[].connection_id": [] is only for id_field`},
	},
	{
		name: "if_set through a repeated field", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Action: read, IfSet: "nodes.connection_id"})}),
		want: []string{`if_set "nodes.connection_id": nodes is repeated, which if_set cannot enter`},
	},
	{
		name: "if_set and unless_set", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Action: read, IfSet: "id", UnlessSet: "id"})}),
		want: []string{"/test.v1.Extra/M: sets both if_set and unless_set"},
	},

	// Some requirement always applies, so no request reaches the handler
	// unchecked.
	{
		name: "every requirement if_set", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Action: update, IdField: "id", IfSet: "id"})}),
		want: []string{"/test.v1.Extra/M: every requirement is conditional, so a request could meet none"},
	},
	{
		name: "every requirement unless_set", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Action: create, UnlessSet: "id"})}),
		want: []string{"/test.v1.Extra/M: every requirement is conditional"},
	},
	{name: "conditions on different fields", specs: method1(rpc{name: "M", requires: req(
		&latchkeyv1.Requirement{Action: use, IdField: "connection_id", IfSet: "connection_id"},
		&latchkeyv1.Requirement{Action: create, UnlessSet: "id"},
	)}), want: []string{"/test.v1.Extra/M: every requirement is conditional"}},

	// A client stream is checked on its first message only.
	{
		name: "client stream with id_field", specs: method1(rpc{name: "M", clientStream: true, requires: req(needs(update, "id"))}),
		want: []string{"/test.v1.Extra/M: is client streaming, so only its first message would be checked"},
	},
	{
		name: "bidi stream with id_field", specs: method1(rpc{name: "M", clientStream: true, serverStream: true, requires: req(needs(read, ""), needs(update, "id"))}),
		want: []string{"/test.v1.Extra/M: is client streaming"},
	},
	{
		name: "client stream with unless_set", specs: method1(rpc{name: "M", clientStream: true, requires: req(needs(read, ""), &latchkeyv1.Requirement{Action: create, UnlessSet: "id"})}),
		want: []string{"/test.v1.Extra/M: is client streaming"},
	},
	{
		name: "client stream with if_set", specs: method1(rpc{name: "M", clientStream: true, requires: req(needs(read, ""), &latchkeyv1.Requirement{Action: create, IfSet: "id"})}),
		want: []string{"/test.v1.Extra/M: is client streaming"},
	},

	// 7. resolve_parent names a declared child of the checked kind.
	{
		name: "undeclared resolve_parent", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "pipeline", Action: invoke, IdField: "run_id", ResolveParent: "step"})}),
		want: []string{"resolve_parent names kind filament.step, which no service declares"},
	},
	{
		name: "resolve_parent of another kind", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "connection", Action: use, IdField: "run_id", ResolveParent: "run"})}),
		want: []string{"resolve_parent kind filament.run does not descend from the checked kind filament.connection"},
	},
	{
		name: "resolve_parent naming the top", specs: with(grandchildren(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "job", Action: update, IdField: "id", ResolveParent: "flow"})})),
		want: []string{
			"/test.v1.Flows/M: checks ACTION_UPDATE on child kind filament.job directly (check flow with resolve_parent: job instead)",
			"resolve_parent kind filament.flow does not descend from the checked kind filament.job",
		},
	},
	{
		name: "resolve_parent from a child kind", specs: with(grandchildren(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "job", Action: update, IdField: "id", ResolveParent: "step"})})),
		want: []string{"/test.v1.Flows/M: checks ACTION_UPDATE on child kind filament.job directly (check flow with resolve_parent: step instead)"},
	},
	{
		name: "resolve_parent on a tenant action", specs: method1(rpc{name: "M", requires: req(&latchkeyv1.Requirement{Kind: "pipeline", Action: read, ResolveParent: "run"})}),
		want: []string{"ACTION_READ is checked on the tenant, so resolve_parent does not apply"},
	},

	// 8. The registration itself.
	{
		name: "empty domain", domain: "-", specs: ingestion(),
		want: []string{"the domain is empty"},
	},
	{
		name: "reserved domain", domain: "latchkey", specs: ingestion(),
		want: []string{`domain "latchkey" is not a lowercase name, or is reserved`},
	},
	{
		name: "bad domain", domain: "Filament", specs: ingestion(),
		want: []string{`domain "Filament" is not a lowercase name, or is reserved`},
	},
	{
		name: "empty version", version: "-", specs: ingestion(),
		want: []string{"the version is empty"},
	},
	{
		name: "version that is not semver", version: "latest", specs: ingestion(),
		want: []string{`version "latest" is not semver`},
	},
	{
		name: "no services",
		want: []string{"no services were passed"},
	},

	// Retiring.
	{
		name: "retired kind still declared", specs: ingestion(), opts: []Option{WithRetiredKinds("filament.run")},
		want: []string{"kind filament.run is both declared and retired"},
	},
	{
		name: "retired kind of another domain", specs: ingestion(), opts: []Option{WithRetiredKinds("alchemy.function")},
		want: []string{`retired kind "alchemy.function" is not filament.<type>`},
	},
	{
		name: "retired action still declared", specs: ingestion(), opts: []Option{WithRetiredActions("filament.run", read)},
		want: []string{"kind filament.run both declares and retires ACTION_READ"},
	},
	{
		name: "retired unspecified action", specs: ingestion(), opts: []Option{WithRetiredActions("filament.old", latchkeyv1.Action_ACTION_UNSPECIFIED)},
		want: []string{"kind filament.old retires action ACTION_UNSPECIFIED, which is not in the vocabulary"},
	},
	{
		name: "retired kind and its actions", specs: ingestion(), opts: []Option{WithRetiredKinds("filament.old"), WithRetiredActions("filament.old", read)},
		want: []string{"kind filament.old is given to both WithRetiredKinds and WithRetiredActions"},
	},
	{
		name: "retired actions with none", specs: ingestion(), opts: []Option{WithRetiredActions("filament.old")},
		want: []string{"kind filament.old is given to WithRetiredActions with no actions"},
	},
	{
		name: "retired actions of another domain", specs: ingestion(), opts: []Option{WithRetiredActions("alchemy.function", invoke)},
		want: []string{`retired actions name kind "alchemy.function", which is not filament.<type>`},
	},
}

func TestRegistrationRefuses(t *testing.T) {
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			domain, version := cmpOr(tc.domain, "filament"), cmpOr(tc.version, "1.0.0")
			descs := services(t, tc.specs...)
			if tc.specs == nil {
				descs = nil
			}
			r, err := NewRegistration(domain, version, descs, tc.opts...)
			if err == nil {
				t.Fatalf("registered %v", r.Procedures())
			}
			if !errors.Is(err, errProblems) {
				t.Errorf("error %v does not wrap errProblems", err)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q\nwant it to contain %q", err, w)
				}
			}
			if got, want := strings.Count(err.Error(), "; ")+1, len(tc.want); got != want {
				t.Errorf("error has %d problems, want %d: %v", got, want, err)
			}
		})
	}
}

// cmpOr is cmp.Or with "-" standing for an empty value.
func cmpOr(v, def string) string {
	switch v {
	case "":
		return def
	case "-":
		return ""
	}
	return v
}

func TestRegistrationRefusesNilService(t *testing.T) {
	_, err := NewRegistration("filament", "1.0.0", append(services(t, ingestion()...), nil))
	if err == nil || !strings.Contains(err.Error(), "service 3 is nil") {
		t.Fatalf("err = %v", err)
	}
}

// Every problem is reported at once, so a product fixes its annotations in
// one pass.
func TestRegistrationListsEveryProblem(t *testing.T) {
	_, err := NewRegistration("filament", "", services(t, svc{
		name:  "S",
		kinds: []*latchkeyv1.Kind{kind("alchemy.function", read)},
		methods: []rpc{
			{name: "A"},
			{name: "B", requires: req(needs(update, ""))},
			{name: "C", requires: req(needs(read, "nope"))},
		},
	}))
	if err == nil {
		t.Fatal("registered")
	}
	for _, w := range []string{
		"the version is empty",
		`kind "alchemy.function" includes a domain, so write its type, "function" (Latchkey adds filament.)`,
		"/test.v1.S/A: has none",
		"/test.v1.S/B: ACTION_UPDATE is checked on one resource",
		"/test.v1.S/C: ACTION_READ is checked on the tenant",
		`/test.v1.S/C: id_field "nope"`,
	} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q\nwant it to contain %q", err, w)
		}
	}
}

// The version is checked as the server checks it, semver with or without
// the leading v, so a version the server would refuse on every push fails
// at startup instead. datastore/internal/write checks the two agree.
func TestRegistrationVersions(t *testing.T) {
	for _, v := range []string{"1.4.2", "v1.4.2", "1.4.2-rc.1", "v1.4.2+build.5", "v1", "1.2", "0.0.0"} {
		if _, err := NewRegistration("filament", v, services(t, ingestion()...)); err != nil {
			t.Errorf("version %q: %v", v, err)
		}
	}
	for _, v := range []string{"latest", "1.4.2.1", "vv1.2.3", " 1.2.3", "1.4.2 ", "01.2.3", "V1.2.3", "v"} {
		if _, err := NewRegistration("filament", v, services(t, ingestion()...)); err == nil || !strings.Contains(err.Error(), "is not semver") {
			t.Errorf("version %q: %v, want it refused as not semver", v, err)
		}
	}
}

// Options of other libraries that this SDK has no type for are not
// Latchkey's to judge, on either side of Latchkey's range.
func TestRegistrationIgnoresOtherOptions(t *testing.T) {
	for _, n := range []protowire.Number{50000, 50100, 60000} {
		specs := with(svc{name: "S", kinds: []*latchkeyv1.Kind{scoped(kind("thing", read))}, methods: []rpc{{name: "M", public: true, newOption: n}}, newOption: n})
		if _, err := NewRegistration("filament", "1.0.0", services(t, specs...)); err != nil {
			t.Errorf("option %d: %v", n, err)
		}
	}
}

// Problems in a method's second requirement say which one.
func TestRegistrationNamesTheRequirement(t *testing.T) {
	_, err := NewRegistration("filament", "1.0.0", services(t, method1(rpc{name: "M", requires: req(needs(read, ""), needs(update, ""))})...))
	if err == nil || !strings.Contains(err.Error(), "/test.v1.Extra/M requirement 2: ACTION_UPDATE") {
		t.Fatalf("err = %v", err)
	}
}

// The shapes the refusals stop short of are accepted.
func TestRegistrationAcceptsTheEdges(t *testing.T) {
	specs := method1(rpc{name: "Presence", requires: req(
		needs(read, ""),
		// Presence of a map or a list means it is not empty.
		&latchkeyv1.Requirement{Action: update, IdField: "id", IfSet: "labels"},
		&latchkeyv1.Requirement{Action: update, IdField: "id", UnlessSet: "ids"},
		&latchkeyv1.Requirement{Action: update, IdField: "id", IfSet: "graph"},
	)})
	extra := &specs[len(specs)-1]
	extra.methods = append(extra.methods,
		rpc{name: "Nested", requires: req(needs(update, "nodes[].tags[]"))},
		rpc{name: "Each", requires: req(needs(del, "ids[]"))},
		rpc{name: "Mixed", requires: req(needs(read, ""), &latchkeyv1.Requirement{Action: use, IdField: "connection_id", IfSet: "connection_id"})},
		rpc{name: "Tail", serverStream: true, requires: req(needs(read, ""), needs(update, "id"))},
		rpc{name: "Upload", clientStream: true, requires: req(needs(create, ""))},
		rpc{name: "Chat", clientStream: true, serverStream: true, authenticated: true},
		// Tenant checks on a child kind need no parent.
		rpc{name: "ListRuns", requires: req(needsOn("run", read, ""))},
	)
	r, err := NewRegistration("filament", "1.0.0", services(t, specs...))
	if err != nil {
		t.Fatal(err)
	}
	steps := r.methods["/test.v1.Extra/Nested"].requirements[0].id.steps
	if len(steps) != 2 || !steps[0].each || !steps[1].each {
		t.Errorf("nodes[].tags[] compiled to %+v", steps)
	}
}

// A resource check on a grandchild runs on the top of its chain, whatever
// the depth, and the hint for a direct check names that kind.
func TestRegistrationResolvesGrandchildren(t *testing.T) {
	specs := with(grandchildren(rpc{name: "UpdateStep", requires: req(&latchkeyv1.Requirement{
		Kind: "flow", Action: update, IdField: "id", ResolveParent: "step",
	})}))
	r, err := NewRegistration("filament", "1.0.0", services(t, specs...))
	if err != nil {
		t.Fatal(err)
	}
	q := r.methods["/test.v1.Flows/UpdateStep"].requirements[0]
	if q.kind != "filament.flow" || q.resolveParent != "filament.step" {
		t.Errorf("compiled to %+v", q)
	}
}

// Annotations name kinds by type, so a shared proto registers under any
// product, as Filament and Alchemy both register identity's AuthService. The
// domain is added to every kind name the annotations hold, and nowhere else.
func TestRegistrationAddsTheDomain(t *testing.T) {
	descs := services(t, svc{
		name:  "AuthService",
		kinds: []*latchkeyv1.Kind{scoped(kind("member", read, update)), child("session", "member", read, update)},
		methods: []rpc{
			{name: "GetMember", requires: req(needs(read, ""))},
			{name: "ListSessions", requires: req(needsOn("session", read, ""))},
			{name: "EndSession", requires: req(&latchkeyv1.Requirement{Kind: "member", Action: update, IdField: "id", ResolveParent: "session"})},
		},
	})
	for _, domain := range []string{"filament", "alchemy"} {
		t.Run(domain, func(t *testing.T) {
			r, err := NewRegistration(domain, "1.0.0", descs)
			if err != nil {
				t.Fatal(err)
			}
			member, session := domain+".member", domain+".session"
			want := []*latchkeyv1.Kind{scoped(kind(member, read, update)), child(session, member, read, update)}
			if got := r.push.GetKinds(); !slices.EqualFunc(got, want, func(a, b *latchkeyv1.Kind) bool { return proto.Equal(a, b) }) {
				t.Errorf("pushed kinds %v, want %v", got, want)
			}
			for proc, w := range map[string]requirement{
				"/test.v1.AuthService/GetMember":    {kind: member}, // the service's first kind
				"/test.v1.AuthService/ListSessions": {kind: session},
				"/test.v1.AuthService/EndSession":   {kind: member, resolveParent: session},
			} {
				q := r.methods[proc].requirements[0]
				if q.kind != w.kind || q.resolveParent != w.resolveParent {
					t.Errorf("%s checks %s resolving %q, want %s resolving %q", proc, q.kind, q.resolveParent, w.kind, w.resolveParent)
				}
			}
		})
	}
}

// A broken service passed twice reports its problems once.
func TestRegistrationReportsARepeatedServiceOnce(t *testing.T) {
	descs := services(t, method1(rpc{name: "M"})...)
	_, err := NewRegistration("filament", "1.0.0", append(descs, descs[len(descs)-1]))
	if err == nil || strings.Count(err.Error(), "/test.v1.Extra/M: has none") != 1 {
		t.Fatalf("err = %v", err)
	}
}

// One descriptor passed twice compiles once. Two descriptors of one service
// are two copies of its proto and are refused, whether they differ, as an
// older vendored copy with an unannotated method would, or look identical,
// since the request messages behind them may still differ.
func TestRegistrationRefusesTwoCopiesOfAService(t *testing.T) {
	descs := services(t, ingestion()...)
	if _, err := NewRegistration("filament", "1.0.0", append(descs, descs[0])); err != nil {
		t.Fatalf("one descriptor twice: %v", err)
	}

	ping := svc{name: "S", methods: []rpc{{name: "Ping", public: true}}}
	write := svc{name: "S", methods: []rpc{{name: "Ping", public: true}, {name: "Write"}}}
	for name, copies := range map[string][]protoreflect.ServiceDescriptor{
		"different": append(services(t, ping), services(t, write)...),
		"identical": append(services(t, ping), services(t, ping)...),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewRegistration("filament", "1.0.0", append(services(t, ingestion()...), copies...))
			if err == nil || !strings.Contains(err.Error(), "two different descriptors of service test.v1.S were passed") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
