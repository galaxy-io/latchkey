package server_test

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

func upsertSubject(version int64, s *latchkeyv1.Subject, displayName string, active bool) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: version, Change: &latchkeyv1.DirectoryChange_UpsertSubject{
		UpsertSubject: &latchkeyv1.SubjectRecord{Subject: s, DisplayName: displayName, Active: active},
	}}
}

func upsertGroup(version int64, externalID, name string) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: version, Change: &latchkeyv1.DirectoryChange_UpsertGroup{
		UpsertGroup: &latchkeyv1.DirectoryGroup{ExternalId: externalID, Name: name},
	}}
}

func addMember(version int64, externalID string, s *latchkeyv1.Subject) *latchkeyv1.DirectoryChange {
	return &latchkeyv1.DirectoryChange{SourceVersion: version, Change: &latchkeyv1.DirectoryChange_AddMember{
		AddMember: &latchkeyv1.GroupMemberChange{GroupExternalId: externalID, Subject: s},
	}}
}

func applyChanges(t *testing.T, a api, changes ...*latchkeyv1.DirectoryChange) *latchkeyv1.ApplyDirectoryChangesResponse {
	t.Helper()
	resp, err := a.dir.ApplyDirectoryChanges(t.Context(), as("mgmt", &latchkeyv1.ApplyDirectoryChangesRequest{Tenant: "acme", Changes: changes}))
	if err != nil {
		t.Fatalf("ApplyDirectoryChanges: %v", err)
	}
	return resp.Msg
}

// Only the directory owner, from outside any tenant, may call
// DirectoryService.
func TestDirectoryRules(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	apply := func(token string) error {
		_, err := a.dir.ApplyDirectoryChanges(ctx, as(token, &latchkeyv1.ApplyDirectoryChangesRequest{Tenant: "acme"}))
		return err
	}
	replace := func(token string) error {
		_, err := a.dir.ReplaceDirectoryGroupMembers(ctx, as(token, &latchkeyv1.ReplaceDirectoryGroupMembersRequest{Tenant: "acme", GroupExternalId: "ext-eng"}))
		return err
	}
	for name, call := range map[string]func(string) error{"apply": apply, "replace": replace} {
		t.Run(name, func(t *testing.T) {
			if code := codeOf(call("mgmt")); code == connect.CodePermissionDenied || code == connect.CodeUnauthenticated {
				t.Errorf("directory owner: code = %v, want allowed", code)
			}
			for _, token := range []string{"tenant-mgmt", "alice", "bob", "ops", "filament"} {
				if code := codeOf(call(token)); code != connect.CodePermissionDenied {
					t.Errorf("%s: code = %v, want permission_denied", token, code)
				}
			}
		})
	}
}

func TestDirectorySync(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()

	first := applyChanges(t, a,
		upsertSubject(1, user("dana"), "Dana", true),
		upsertSubject(1, user("erin"), "Erin", true),
		upsertGroup(1, "ext-eng", "Engineering"),
		addMember(2, "ext-eng", user("dana")),
	)
	if first.GetApplied() != 4 || first.GetSkipped() != 0 || first.GetRevision() == 0 {
		t.Fatalf("first sync = %v", first)
	}

	// The tenant's Admin sees the synced records at once, read only.
	dana, err := a.subjects.GetSubject(ctx, as("alice", &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: user("dana")}))
	if err != nil {
		t.Fatal(err)
	}
	if r := dana.Msg.GetSubject(); r.GetSource() != latchkeyv1.SubjectSource_SUBJECT_SOURCE_DIRECTORY || r.GetDisplayName() != "Dana" || dana.Msg.GetRevision() != first.GetRevision() {
		t.Errorf("dana = %v at %d", r, dana.Msg.GetRevision())
	}
	groups, err := a.groups.ListGroups(ctx, as("alice", &latchkeyv1.ListGroupsRequest{Tenant: "acme", Search: "engineering"}))
	if err != nil || len(groups.Msg.GetGroups()) != 1 {
		t.Fatalf("groups = %v, %v", groups, err)
	}
	eng := groups.Msg.GetGroups()[0]
	if eng.GetSource() != latchkeyv1.GroupSource_GROUP_SOURCE_DIRECTORY || eng.GetExternalId() != "ext-eng" {
		t.Errorf("group = %v", eng)
	}
	if _, err := a.groups.AddMembers(ctx, as("alice", &latchkeyv1.AddMembersRequest{Tenant: "acme", GroupId: eng.GetId(), Subjects: []*latchkeyv1.Subject{user("erin")}})); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("admin edits a directory group: code = %v, want failed_precondition", codeOf(err))
	}

	// The same changes again, and an older one, are skipped and bump nothing.
	again := applyChanges(t, a,
		upsertSubject(1, user("dana"), "Dana", true),
		upsertGroup(1, "ext-eng", "Engineering"),
		addMember(2, "ext-eng", user("dana")),
		upsertSubject(0, user("dana"), "Old Dana", true),
	)
	if again.GetApplied() != 0 || again.GetSkipped() != 4 || again.GetRevision() != first.GetRevision() {
		t.Errorf("repeat sync = %v, want everything skipped at %d", again, first.GetRevision())
	}

	// A binding on the directory group grants through it.
	if _, err := a.bindings.CreateBinding(ctx, as("alice", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "creator", Member: groupMember(eng.GetId()), Scope: tenantScope(),
	})); err != nil {
		t.Fatal(err)
	}
	if got := check(t, a, pipelineCheck(user("dana"), update, "abc123")); !got.GetAllowed() {
		t.Errorf("dana through Engineering = %v, want allowed", got)
	}

	// A full membership is applied as a diff.
	replaced, err := a.dir.ReplaceDirectoryGroupMembers(ctx, as("mgmt", &latchkeyv1.ReplaceDirectoryGroupMembersRequest{
		Tenant: "acme", GroupExternalId: "ext-eng", SourceVersion: 3, Subjects: []*latchkeyv1.Subject{user("erin")},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if replaced.Msg.GetAdded() != 1 || replaced.Msg.GetRemoved() != 1 || replaced.Msg.GetRevision() <= first.GetRevision() {
		t.Errorf("replace = %v", replaced.Msg)
	}
	members, err := a.groups.ListMembers(ctx, as("alice", &latchkeyv1.ListMembersRequest{Tenant: "acme", GroupId: eng.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	if got := members.Msg.GetSubjects(); len(got) != 1 || got[0].GetId() != "erin" {
		t.Errorf("members = %v, want erin", got)
	}
	if got := check(t, a, pipelineCheck(user("dana"), update, "abc123")); got.GetAllowed() {
		t.Errorf("dana after leaving Engineering = %v, want denied", got)
	}

	// Deactivating denies everything.
	applyChanges(t, a, &latchkeyv1.DirectoryChange{SourceVersion: 4, Change: &latchkeyv1.DirectoryChange_DeactivateSubject{DeactivateSubject: user("erin")}})
	if got := check(t, a, pipelineCheck(user("erin"), read, "")); got.GetAllowed() || got.GetReason() != latchkeyv1.DenyReason_DENY_REASON_SUBJECT_INACTIVE {
		t.Errorf("erin after deactivating = %v", got)
	}

	// Deleting the group keeps its binding for a recreated group.
	deleted := applyChanges(t, a, &latchkeyv1.DirectoryChange{SourceVersion: 5, Change: &latchkeyv1.DirectoryChange_DeleteGroup{DeleteGroup: "ext-eng"}})
	if deleted.GetApplied() != 1 {
		t.Errorf("delete = %v", deleted)
	}
	bindings := listBindings(t, a, &latchkeyv1.ListBindingsRequest{Tenant: "acme"})
	if !slices.ContainsFunc(bindings.GetBindings(), func(b *latchkeyv1.Binding) bool { return b.GetMember().GetGroupId() == eng.GetId() }) {
		t.Error("the deleted group's binding is gone")
	}
}

func TestDirectoryErrors(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	applyChanges(t, a, upsertGroup(1, "ext-eng", "Engineering"))
	apply := func(tenant string, changes ...*latchkeyv1.DirectoryChange) error {
		_, err := a.dir.ApplyDirectoryChanges(ctx, as("mgmt", &latchkeyv1.ApplyDirectoryChangesRequest{Tenant: tenant, Changes: changes}))
		return err
	}
	replace := func(group string, subjects ...*latchkeyv1.Subject) error {
		_, err := a.dir.ReplaceDirectoryGroupMembers(ctx, as("mgmt", &latchkeyv1.ReplaceDirectoryGroupMembersRequest{
			Tenant: "acme", GroupExternalId: group, SourceVersion: 9, Subjects: subjects,
		}))
		return err
	}
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"an empty change", apply("acme", &latchkeyv1.DirectoryChange{SourceVersion: 1}), connect.CodeInvalidArgument},
		{"an untyped subject", apply("acme", upsertSubject(1, &latchkeyv1.Subject{Id: "dana"}, "", true)), connect.CodeInvalidArgument},
		{"a group with no external id", apply("acme", upsertGroup(1, "", "Ops")), connect.CodeInvalidArgument},
		{"a taken group name", apply("acme", upsertGroup(1, "ext-other", "Engineering")), connect.CodeAlreadyExists},
		{"a member nobody synced", apply("acme", addMember(2, "ext-eng", user("nobody"))), connect.CodeNotFound},
		{"an unknown group", apply("acme", upsertSubject(1, user("dana"), "", true), addMember(2, "ext-none", user("dana"))), connect.CodeNotFound},
		{"an unprovisioned tenant", apply("initech", upsertSubject(1, user("dana"), "", true)), connect.CodeNotFound},
		{"replace an unknown group", replace("ext-none"), connect.CodeNotFound},
		{"replace with an untyped subject", replace("ext-eng", &latchkeyv1.Subject{Id: "dana"}), connect.CodeInvalidArgument},
	} {
		if got := codeOf(tc.err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", tc.name, got, tc.err, tc.want)
		}
	}

	// A refused change undoes the changes before it in the same request.
	if _, err := a.subjects.GetSubject(ctx, as("alice", &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: user("dana")})); codeOf(err) != connect.CodeNotFound {
		t.Errorf("dana after a failed sync: code = %v, want not_found", codeOf(err))
	}
}
