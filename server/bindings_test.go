package server_test

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

func subjectMember(s *latchkeyv1.Subject) *latchkeyv1.Member {
	return &latchkeyv1.Member{Member: &latchkeyv1.Member_Subject{Subject: s}}
}

func groupMember(id string) *latchkeyv1.Member {
	return &latchkeyv1.Member{Member: &latchkeyv1.Member_GroupId{GroupId: id}}
}

func tenantScope() *latchkeyv1.Scope {
	return &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Tenant{Tenant: &emptypb.Empty{}}}
}

func resourceScope(kind, id string) *latchkeyv1.Scope {
	return &latchkeyv1.Scope{Scope: &latchkeyv1.Scope_Resource{Resource: &latchkeyv1.ResourceRef{Kind: kind, Id: id}}}
}

func listBindings(t *testing.T, a api, req *latchkeyv1.ListBindingsRequest) *latchkeyv1.ListBindingsResponse {
	t.Helper()
	req.Tenant = "acme"
	resp, err := a.bindings.ListBindings(t.Context(), as("alice", req))
	if err != nil {
		t.Fatal(err)
	}
	return resp.Msg
}

func bindingIDs(bindings []*latchkeyv1.Binding) []string {
	out := make([]string, len(bindings))
	for i, b := range bindings {
		out[i] = b.GetId()
	}
	return out
}

// Only an Admin of the tenant a request names may manage its bindings. Only
// the owner of a kind's domain, from outside any tenant, may purge it.
func TestBindingRules(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	tenantAdminOnly(t, map[string]func(string) error{
		"create": func(token string) error {
			_, err := a.bindings.CreateBinding(ctx, as(token, &latchkeyv1.CreateBindingRequest{
				Tenant: "acme", Role: "creator", Member: subjectMember(user("alice")), Scope: tenantScope(),
			}))
			return err
		},
		"delete": func(token string) error {
			_, err := a.bindings.DeleteBinding(ctx, as(token, &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: "77777777-0000-0000-0000-00000000ffff"}))
			return err
		},
		"list": func(token string) error {
			_, err := a.bindings.ListBindings(ctx, as(token, &latchkeyv1.ListBindingsRequest{Tenant: "acme"}))
			return err
		},
	})

	purge := func(kind string) func(string) error {
		return func(token string) error {
			_, err := a.bindings.PurgeResource(ctx, as(token, &latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: kind, ResourceId: "abc"}))
			return err
		}
	}
	for _, tc := range []struct {
		name  string
		call  func(token string) error
		token string
		want  connect.Code
	}{
		{"owner purges its kind", purge("filament.pipeline"), "filament", 0},
		{"owner purges an unregistered kind of its domain", purge("filament.ghost"), "filament", 0},
		{"another domain's owner", purge("filament.pipeline"), "alchemy", connect.CodePermissionDenied},
		{"owner purges another domain's kind", purge("alchemy.model"), "filament", connect.CodePermissionDenied},
		{"owner purges a kind with no domain", purge("filament"), "filament", connect.CodePermissionDenied},
		{"owner's id from a tenant", purge("filament.pipeline"), "tenant-filament", connect.CodePermissionDenied},
		{"tenant admin", purge("filament.pipeline"), "alice", connect.CodePermissionDenied},
		{"operator", purge("filament.pipeline"), "ops", connect.CodePermissionDenied},
		{"no token", purge("filament.pipeline"), "", connect.CodeUnauthenticated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := codeOf(tc.call(tc.token)); got != tc.want {
				t.Errorf("code = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBindings(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	addSubject(t, a, user("bob"), "", "")
	dataEng := createGroup(t, a, "data-eng").GetGroup().GetId()

	// A new tenant has Everyone as Viewer and its first Admin.
	initial := listBindings(t, a, &latchkeyv1.ListBindingsRequest{})
	var viewerAll, firstAdmin string
	for _, b := range initial.GetBindings() {
		switch {
		case b.GetRole() == "viewer" && b.GetMember().GetGroupId() != "" && b.GetScope().GetTenant() != nil:
			viewerAll = b.GetId()
		case b.GetRole() == "admin" && b.GetMember().GetSubject().GetId() == "alice" && b.GetScope().GetTenant() != nil:
			firstAdmin = b.GetId()
		}
	}
	if len(initial.GetBindings()) != 2 || viewerAll == "" || firstAdmin == "" {
		t.Fatalf("bindings = %v, want Everyone as Viewer and alice as Admin", initial.GetBindings())
	}

	created, err := a.bindings.CreateBinding(ctx, as("alice", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "creator", Member: subjectMember(user("bob")), Scope: resourceScope("filament.pipeline", "abc"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	onPipeline := created.Msg.GetBinding()
	if onPipeline.GetRole() != "creator" || onPipeline.GetMember().GetSubject().GetId() != "bob" ||
		onPipeline.GetScope().GetResource().GetId() != "abc" || onPipeline.GetCreatedBy() != "user:alice" || onPipeline.GetCreatedAt() == nil {
		t.Errorf("created = %v", onPipeline)
	}
	if created.Msg.GetRevision() <= initial.GetRevision() {
		t.Errorf("create revision = %d, want above %d", created.Msg.GetRevision(), initial.GetRevision())
	}
	grouped, err := a.bindings.CreateBinding(ctx, as("alice", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "viewer", Member: groupMember(strings.ToUpper(dataEng)), Scope: tenantScope(),
	}))
	if err != nil {
		t.Fatal(err)
	}
	groupView := grouped.Msg.GetBinding().GetId()
	if got := grouped.Msg.GetBinding().GetMember().GetGroupId(); got != dataEng {
		t.Errorf("group binding member = %s, want the canonical %s", got, dataEng)
	}

	// The writes are in the snapshot before CreateBinding returns, with who
	// made them and when, in creation order and then by id, as the engine
	// reads them. Bindings made in the same instant tie on time.
	all := listBindings(t, a, &latchkeyv1.ListBindingsRequest{})
	if all.GetRevision() != grouped.Msg.GetRevision() {
		t.Errorf("list revision = %d, want %d", all.GetRevision(), grouped.Msg.GetRevision())
	}
	ids := bindingIDs(all.GetBindings())
	if want := []string{viewerAll, firstAdmin, onPipeline.GetId(), groupView}; !sameSet(ids, want) {
		t.Fatalf("bindings = %v, want %v", ids, want)
	}
	if !slices.IsSortedFunc(all.GetBindings(), func(a, b *latchkeyv1.Binding) int {
		return cmp.Or(a.GetCreatedAt().AsTime().Compare(b.GetCreatedAt().AsTime()), cmp.Compare(a.GetId(), b.GetId()))
	}) {
		t.Errorf("bindings are not in creation order: %v", all.GetBindings())
	}
	for _, listed := range all.GetBindings() {
		if listed.GetId() == onPipeline.GetId() && !proto.Equal(listed, onPipeline) {
			t.Errorf("listed = %v, want %v", listed, onPipeline)
		}
	}

	// Each filter keeps the list's order. only is the full list cut to the
	// bindings named.
	only := func(want ...string) []string {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !slices.Contains(want, id) })
	}
	for _, tc := range []struct {
		name string
		req  *latchkeyv1.ListBindingsRequest
		want []string
	}{
		{"a subject", &latchkeyv1.ListBindingsRequest{Member: subjectMember(user("bob"))}, only(onPipeline.GetId())},
		{"a group in any case", &latchkeyv1.ListBindingsRequest{Member: groupMember(strings.ToUpper(dataEng))}, only(groupView)},
		{"a service with a user's id", &latchkeyv1.ListBindingsRequest{Member: subjectMember(service("bob"))}, nil},
		{"a role", &latchkeyv1.ListBindingsRequest{Role: "viewer"}, only(viewerAll, groupView)},
		{"an unknown role", &latchkeyv1.ListBindingsRequest{Role: "nope"}, nil},
		{"tenant scope", &latchkeyv1.ListBindingsRequest{Scope: tenantScope()}, only(viewerAll, firstAdmin, groupView)},
		{"every resource of a kind", &latchkeyv1.ListBindingsRequest{Scope: resourceScope("filament.pipeline", "")}, only(onPipeline.GetId())},
		{"one resource", &latchkeyv1.ListBindingsRequest{Scope: resourceScope("filament.pipeline", "abc")}, only(onPipeline.GetId())},
		{"another resource", &latchkeyv1.ListBindingsRequest{Scope: resourceScope("filament.pipeline", "def")}, nil},
		{"every filter", &latchkeyv1.ListBindingsRequest{Member: subjectMember(user("bob")), Role: "creator", Scope: resourceScope("filament.pipeline", "abc")}, only(onPipeline.GetId())},
		{"filters that disagree", &latchkeyv1.ListBindingsRequest{Member: subjectMember(user("bob")), Role: "viewer"}, nil},
	} {
		if got := bindingIDs(listBindings(t, a, tc.req).GetBindings()); !slices.Equal(got, tc.want) {
			t.Errorf("%s: bindings = %v, want %v", tc.name, got, tc.want)
		}
	}
	page := listBindings(t, a, &latchkeyv1.ListBindingsRequest{Pagination: &latchkeyv1.PaginationRequest{PageSize: 3, Cursor: proto.String(encodeOffset(3))}})
	if got := bindingIDs(page.GetBindings()); !slices.Equal(got, ids[3:]) || page.GetPagination().GetTotal() != 4 {
		t.Errorf("second page = %v of %d", got, page.GetPagination().GetTotal())
	}

	deleted, err := a.bindings.DeleteBinding(ctx, as("alice", &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: groupView}))
	if err != nil {
		t.Fatal(err)
	}
	after := listBindings(t, a, &latchkeyv1.ListBindingsRequest{})
	if got, want := bindingIDs(after.GetBindings()), only(viewerAll, firstAdmin, onPipeline.GetId()); !slices.Equal(got, want) || after.GetRevision() != deleted.Msg.GetRevision() {
		t.Errorf("after delete = %v at %d, want %v at %d", got, after.GetRevision(), want, deleted.Msg.GetRevision())
	}

	// The owner purges a deleted pipeline's bindings. A second purge has
	// nothing to do, so it returns revision zero.
	purge := func() *latchkeyv1.PurgeResourceResponse {
		resp, err := a.bindings.PurgeResource(ctx, as("filament", &latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: "filament.pipeline", ResourceId: "abc"}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Msg
	}
	if rev := purge().GetRevision(); rev <= deleted.Msg.GetRevision() {
		t.Errorf("purge revision = %d, want above %d", rev, deleted.Msg.GetRevision())
	}
	if got, want := bindingIDs(listBindings(t, a, &latchkeyv1.ListBindingsRequest{}).GetBindings()), only(viewerAll, firstAdmin); !slices.Equal(got, want) {
		t.Errorf("after purge = %v, want %v", got, want)
	}
	if rev := purge().GetRevision(); rev != 0 {
		t.Errorf("second purge revision = %d, want 0", rev)
	}
}

// sameSet reports whether a and b hold the same ids, in any order.
func sameSet(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func TestBindingErrors(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	addSubject(t, a, user("bob"), "", "")
	if _, err := a.roles.CreateRole(ctx, as("alice", &latchkeyv1.CreateRoleRequest{Tenant: "acme", Name: "editor", Permissions: pipelineEditor()})); err != nil {
		t.Fatal(err)
	}
	if _, err := a.bindings.CreateBinding(ctx, as("alice", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "editor", Member: subjectMember(user("bob")), Scope: resourceScope("filament.pipeline", "abc"),
	})); err != nil {
		t.Fatal(err)
	}

	create := func(role string, member *latchkeyv1.Member, scope *latchkeyv1.Scope) error {
		_, err := a.bindings.CreateBinding(ctx, as("alice", &latchkeyv1.CreateBindingRequest{Tenant: "acme", Role: role, Member: member, Scope: scope}))
		return err
	}
	list := func(req *latchkeyv1.ListBindingsRequest) error {
		req.Tenant = "acme"
		_, err := a.bindings.ListBindings(ctx, as("alice", req))
		return err
	}
	bob := subjectMember(user("bob"))
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"an unknown role", create("nope", bob, tenantScope()), connect.CodeNotFound},
		{"an unknown member", create("viewer", subjectMember(user("nobody")), tenantScope()), connect.CodeInvalidArgument},
		{"an unknown group", create("viewer", groupMember("77777777-0000-0000-0000-00000000ffff"), tenantScope()), connect.CodeInvalidArgument},
		{"no member", create("viewer", nil, tenantScope()), connect.CodeInvalidArgument},
		{"a member with no type", create("viewer", subjectMember(&latchkeyv1.Subject{Id: "bob"}), tenantScope()), connect.CodeInvalidArgument},
		{"no scope", create("viewer", bob, nil), connect.CodeInvalidArgument},
		{"an empty scope", create("viewer", bob, &latchkeyv1.Scope{}), connect.CodeInvalidArgument},
		{"a resource with no id", create("creator", bob, resourceScope("filament.pipeline", "")), connect.CodeInvalidArgument},
		{"a resource with no kind", create("creator", bob, resourceScope("", "abc")), connect.CodeInvalidArgument},
		{"a resource of a kind that is not resource scoped", create("creator", bob, resourceScope("filament.run", "r1")), connect.CodeInvalidArgument},
		{"a role that grants nothing on one resource", create("viewer", bob, resourceScope("filament.pipeline", "abc")), connect.CodeInvalidArgument},
		{"delete an unknown binding", func() error {
			_, err := a.bindings.DeleteBinding(ctx, as("alice", &latchkeyv1.DeleteBindingRequest{Tenant: "acme", BindingId: "77777777-0000-0000-0000-00000000ffff"}))
			return err
		}(), connect.CodeNotFound},
		{"delete a role with bindings", func() error {
			_, err := a.roles.DeleteRole(ctx, as("alice", &latchkeyv1.DeleteRoleRequest{Tenant: "acme", Role: "editor"}))
			return err
		}(), connect.CodeFailedPrecondition},
		{"filter by an empty member", list(&latchkeyv1.ListBindingsRequest{Member: &latchkeyv1.Member{}}), connect.CodeInvalidArgument},
		{"filter by an empty scope", list(&latchkeyv1.ListBindingsRequest{Scope: &latchkeyv1.Scope{}}), connect.CodeInvalidArgument},
		{"filter by a resource with no kind", list(&latchkeyv1.ListBindingsRequest{Scope: resourceScope("", "abc")}), connect.CodeInvalidArgument},
		{"purge with no resource id", func() error {
			_, err := a.bindings.PurgeResource(ctx, as("filament", &latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: "filament.pipeline"}))
			return err
		}(), connect.CodeInvalidArgument},
		{"purge in a tenant that is not provisioned", func() error {
			_, err := a.bindings.PurgeResource(ctx, as("filament", &latchkeyv1.PurgeResourceRequest{Tenant: "globex", Kind: "filament.pipeline", ResourceId: "abc"}))
			return err
		}(), connect.CodeNotFound},
	} {
		if got := codeOf(tc.err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", tc.name, got, tc.err, tc.want)
		}
	}
}
