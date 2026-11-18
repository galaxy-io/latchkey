package server_test

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

func createGroup(t *testing.T, a api, name string) *latchkeyv1.CreateGroupResponse {
	t.Helper()
	resp, err := a.groups.CreateGroup(t.Context(), as("alice", &latchkeyv1.CreateGroupRequest{Tenant: "acme", Name: name}))
	if err != nil {
		t.Fatalf("CreateGroup(%s): %v", name, err)
	}
	return resp.Msg
}

func listGroups(t *testing.T, a api, req *latchkeyv1.ListGroupsRequest) *latchkeyv1.ListGroupsResponse {
	t.Helper()
	req.Tenant = "acme"
	resp, err := a.groups.ListGroups(t.Context(), as("alice", req))
	if err != nil {
		t.Fatal(err)
	}
	return resp.Msg
}

func listMembers(t *testing.T, a api, groupID string) []string {
	t.Helper()
	resp, err := a.groups.ListMembers(t.Context(), as("alice", &latchkeyv1.ListMembersRequest{Tenant: "acme", GroupId: groupID}))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(resp.Msg.GetSubjects()))
	for i, s := range resp.Msg.GetSubjects() {
		out[i] = s.GetId()
	}
	return out
}

func groupNames(groups []*latchkeyv1.Group) []string {
	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = g.GetName()
	}
	return out
}

// allMembersID is acme's Everyone group, which the server lists first.
func allMembersID(t *testing.T, a api) string {
	t.Helper()
	g := listGroups(t, a, &latchkeyv1.ListGroupsRequest{}).GetGroups()[0]
	if g.GetSource() != latchkeyv1.GroupSource_GROUP_SOURCE_BUILTIN {
		t.Fatalf("first group = %v, want Everyone", g)
	}
	return g.GetId()
}

// Only an Admin of the tenant a request names, calling from inside it, may
// call GroupService.
func TestGroupRules(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	group := createGroup(t, a, "data-eng").GetGroup().GetId()
	tenantAdminOnly(t, map[string]func(string) error{
		"create": func(token string) error {
			_, err := a.groups.CreateGroup(ctx, as(token, &latchkeyv1.CreateGroupRequest{Tenant: "acme", Name: "ops"}))
			return err
		},
		"update": func(token string) error {
			_, err := a.groups.UpdateGroup(ctx, as(token, &latchkeyv1.UpdateGroupRequest{Tenant: "acme", GroupId: group, Name: "data"}))
			return err
		},
		"delete": func(token string) error {
			_, err := a.groups.DeleteGroup(ctx, as(token, &latchkeyv1.DeleteGroupRequest{Tenant: "acme", GroupId: "77777777-0000-0000-0000-00000000ffff"}))
			return err
		},
		"list": func(token string) error {
			_, err := a.groups.ListGroups(ctx, as(token, &latchkeyv1.ListGroupsRequest{Tenant: "acme"}))
			return err
		},
		"add members": func(token string) error {
			_, err := a.groups.AddMembers(ctx, as(token, &latchkeyv1.AddMembersRequest{Tenant: "acme", GroupId: group, Subjects: []*latchkeyv1.Subject{user("alice")}}))
			return err
		},
		"remove members": func(token string) error {
			_, err := a.groups.RemoveMembers(ctx, as(token, &latchkeyv1.RemoveMembersRequest{Tenant: "acme", GroupId: group, Subjects: []*latchkeyv1.Subject{user("bob")}}))
			return err
		},
		"list members": func(token string) error {
			_, err := a.groups.ListMembers(ctx, as(token, &latchkeyv1.ListMembersRequest{Tenant: "acme", GroupId: group}))
			return err
		},
	})
}

func TestGroups(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	all := allMembersID(t, a)
	addSubject(t, a, user("bob"), "", "")
	addSubject(t, a, user("carol"), "", "")
	addSubject(t, a, service("ci"), "", "")

	created := createGroup(t, a, "data-eng")
	dataEng := created.GetGroup()
	if dataEng.GetSource() != latchkeyv1.GroupSource_GROUP_SOURCE_MANUAL || dataEng.GetId() == "" {
		t.Errorf("created = %v, want a manual group", dataEng)
	}
	createGroup(t, a, "Platform")

	added, err := a.groups.AddMembers(ctx, as("alice", &latchkeyv1.AddMembersRequest{
		Tenant: "acme", GroupId: dataEng.GetId(), Subjects: []*latchkeyv1.Subject{user("carol"), service("ci"), user("bob")},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if added.Msg.GetRevision() <= created.GetRevision() {
		t.Errorf("add members revision = %d, want above %d", added.Msg.GetRevision(), created.GetRevision())
	}
	// Members come by type, then id, and the group id in any case.
	if got := listMembers(t, a, strings.ToUpper(dataEng.GetId())); !slices.Equal(got, []string{"ci", "bob", "carol"}) {
		t.Errorf("data-eng members = %v", got)
	}

	// Everyone is every active user, computed.
	if got := listMembers(t, a, all); !slices.Equal(got, []string{"alice", "bob", "carol"}) {
		t.Errorf("Everyone = %v", got)
	}
	if _, err := a.subjects.SetSubjectActive(ctx, as("alice", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: user("carol")})); err != nil {
		t.Fatal(err)
	}
	if got := listMembers(t, a, all); !slices.Equal(got, []string{"alice", "bob"}) {
		t.Errorf("Everyone after deactivating carol = %v", got)
	}

	if _, err := a.groups.RemoveMembers(ctx, as("alice", &latchkeyv1.RemoveMembersRequest{
		Tenant: "acme", GroupId: dataEng.GetId(), Subjects: []*latchkeyv1.Subject{user("carol"), service("ci")},
	})); err != nil {
		t.Fatal(err)
	}
	if got := listMembers(t, a, dataEng.GetId()); !slices.Equal(got, []string{"bob"}) {
		t.Errorf("data-eng members after removing = %v", got)
	}

	renamed, err := a.groups.UpdateGroup(ctx, as("alice", &latchkeyv1.UpdateGroupRequest{Tenant: "acme", GroupId: dataEng.GetId(), Name: "Data"}))
	if err != nil {
		t.Fatal(err)
	}
	if g := renamed.Msg.GetGroup(); g.GetName() != "Data" || g.GetId() != dataEng.GetId() {
		t.Errorf("renamed = %v", g)
	}

	// Everyone first, then by name ignoring case.
	list := listGroups(t, a, &latchkeyv1.ListGroupsRequest{})
	if got := groupNames(list.GetGroups()); !slices.Equal(got, []string{"Everyone", "Data", "Platform"}) {
		t.Errorf("groups = %v", got)
	}
	if list.GetRevision() != renamed.Msg.GetRevision() {
		t.Errorf("list revision = %d, want %d", list.GetRevision(), renamed.Msg.GetRevision())
	}
	if got := groupNames(listGroups(t, a, &latchkeyv1.ListGroupsRequest{Search: "DAT"}).GetGroups()); !slices.Equal(got, []string{"Data"}) {
		t.Errorf("search DAT = %v", got)
	}
	page := listGroups(t, a, &latchkeyv1.ListGroupsRequest{Pagination: &latchkeyv1.PaginationRequest{PageSize: 1, Cursor: proto.String(encodeOffset(2))}})
	if got := groupNames(page.GetGroups()); !slices.Equal(got, []string{"Platform"}) || page.GetPagination().GetTotal() != 3 {
		t.Errorf("third page = %v of %d", got, page.GetPagination().GetTotal())
	}

	if _, err := a.groups.DeleteGroup(ctx, as("alice", &latchkeyv1.DeleteGroupRequest{Tenant: "acme", GroupId: dataEng.GetId()})); err != nil {
		t.Fatal(err)
	}
	if got := groupNames(listGroups(t, a, &latchkeyv1.ListGroupsRequest{}).GetGroups()); !slices.Equal(got, []string{"Everyone", "Platform"}) {
		t.Errorf("groups after delete = %v", got)
	}
}

func TestGroupErrors(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	seedDirectory(t, a)
	all := allMembersID(t, a)
	bound := createGroup(t, a, "bound").GetGroup().GetId()
	if _, err := a.bindings.CreateBinding(ctx, as("alice", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "creator", Member: groupMember(bound), Scope: tenantScope(),
	})); err != nil {
		t.Fatal(err)
	}

	// Directory groups list with their source and external id, and their
	// members.
	var engineering *latchkeyv1.Group
	for _, g := range listGroups(t, a, &latchkeyv1.ListGroupsRequest{}).GetGroups() {
		if g.GetId() == directoryGroup {
			engineering = g
		}
	}
	if engineering.GetSource() != latchkeyv1.GroupSource_GROUP_SOURCE_DIRECTORY || engineering.GetExternalId() != "ext-eng" {
		t.Errorf("directory group = %v", engineering)
	}
	if got := listMembers(t, a, directoryGroup); !slices.Equal(got, []string{"dana"}) {
		t.Errorf("directory group members = %v", got)
	}

	create := func(name string) error {
		_, err := a.groups.CreateGroup(ctx, as("alice", &latchkeyv1.CreateGroupRequest{Tenant: "acme", Name: name}))
		return err
	}
	rename := func(id, name string) error {
		_, err := a.groups.UpdateGroup(ctx, as("alice", &latchkeyv1.UpdateGroupRequest{Tenant: "acme", GroupId: id, Name: name}))
		return err
	}
	remove := func(id string) error {
		_, err := a.groups.DeleteGroup(ctx, as("alice", &latchkeyv1.DeleteGroupRequest{Tenant: "acme", GroupId: id}))
		return err
	}
	addMembers := func(id string, subjects ...*latchkeyv1.Subject) error {
		_, err := a.groups.AddMembers(ctx, as("alice", &latchkeyv1.AddMembersRequest{Tenant: "acme", GroupId: id, Subjects: subjects}))
		return err
	}
	removeMembers := func(id string, subjects ...*latchkeyv1.Subject) error {
		_, err := a.groups.RemoveMembers(ctx, as("alice", &latchkeyv1.RemoveMembersRequest{Tenant: "acme", GroupId: id, Subjects: subjects}))
		return err
	}
	members := func(id string) error {
		_, err := a.groups.ListMembers(ctx, as("alice", &latchkeyv1.ListMembersRequest{Tenant: "acme", GroupId: id}))
		return err
	}
	const unknown = "77777777-0000-0000-0000-00000000ffff"
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"create Everyone", create("everyone"), connect.CodeAlreadyExists},
		{"create a taken name", create("bound"), connect.CodeAlreadyExists},
		{"create with no name", create(""), connect.CodeInvalidArgument},
		{"rename Everyone", rename(all, "everyone"), connect.CodeFailedPrecondition},
		{"rename a directory group", rename(directoryGroup, "eng"), connect.CodeFailedPrecondition},
		{"rename an unknown group", rename(unknown, "x"), connect.CodeNotFound},
		{"delete Everyone", remove(all), connect.CodeFailedPrecondition},
		{"delete a directory group", remove(directoryGroup), connect.CodeFailedPrecondition},
		{"delete a group with bindings", remove(bound), connect.CodeFailedPrecondition},
		{"delete an unknown group", remove(unknown), connect.CodeNotFound},
		{"delete with an id that is not a UUID", remove("bound"), connect.CodeNotFound},
		{"add to Everyone", addMembers(all, user("alice")), connect.CodeFailedPrecondition},
		{"add to a directory group", addMembers(directoryGroup, user("alice")), connect.CodeFailedPrecondition},
		{"remove from a directory group", removeMembers(directoryGroup, user("dana")), connect.CodeFailedPrecondition},
		{"add an unknown subject", addMembers(bound, user("nobody")), connect.CodeNotFound},
		{"add a subject with no type", addMembers(bound, &latchkeyv1.Subject{Id: "alice"}), connect.CodeInvalidArgument},
		{"list an unknown group's members", members(unknown), connect.CodeNotFound},
		{"list members by a name", members("bound"), connect.CodeNotFound},
	} {
		if got := codeOf(tc.err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", tc.name, got, tc.err, tc.want)
		}
	}
}
