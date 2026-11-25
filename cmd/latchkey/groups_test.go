package main

import (
	"strings"
	"testing"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

func TestGroups(t *testing.T) {
	l := admin(t)
	l.done(t, "members", "add", "user:alice")
	l.done(t, "members", "add", "user:bob")

	wantIn(t, "create", l.done(t, "groups", "create", "platform"), "Created group platform at revision")
	wantIn(t, "add", l.done(t, "groups", "add", "platform", "user:alice", "user:bob"), "Added 2 members to platform at revision")
	wantIn(t, "members", l.must(t, "groups", "members", "platform"), "user:alice", "user:bob")
	wantIn(t, "remove", l.done(t, "groups", "remove", "platform", "user:bob"), "Removed 1 member from platform at revision")
	if out := l.must(t, "groups", "members", "platform"); strings.Contains(out, "user:bob") {
		t.Fatalf("members after removing bob =\n%s", out)
	}

	wantIn(t, "rename", l.done(t, "groups", "rename", "platform", "infra"), "Renamed group platform to infra at revision")
	wantIn(t, "list", l.must(t, "--layout", "plain", "groups", "list"), "infra", "Manual", "Everyone", "Built-in")
	wantIn(t, "search", l.must(t, "groups", "list", "--search", "INF"), "infra")
	wantIn(t, "explain", l.must(t, "explain", "user:alice"), "infra")

	// Deleting asks first. A closed stdin is not a yes, and no is no.
	_, _, err := l.run(t, "", "groups", "delete", "infra")
	wantErr(t, err, "rerun with --force")
	if _, _, err := l.run(t, "n\n", "groups", "delete", "infra"); err != nil {
		t.Fatal(err)
	}
	wantIn(t, "list after no", l.must(t, "groups", "list"), "infra")
	if _, status, err := l.run(t, "y\n", "groups", "delete", "infra"); err != nil || !strings.Contains(status, "Deleted group infra at revision") {
		t.Fatalf("delete: %v\n%s", err, status)
	}
	if out := l.must(t, "groups", "list"); strings.Contains(out, "infra") {
		t.Fatalf("list after delete =\n%s", out)
	}
}

// A group's id works wherever its name does, though a name search cannot
// find it.
func TestGroupsByID(t *testing.T) {
	l := admin(t)
	l.done(t, "groups", "create", "platform")
	var id string
	for _, line := range strings.Split(l.must(t, "--layout", "plain", "groups", "list"), "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == "platform" {
			id = fields[2]
		}
	}
	if id == "" {
		t.Fatal("platform's id is not listed")
	}
	wantIn(t, "rename by id", l.done(t, "groups", "rename", id, "infra"), "Renamed group platform to infra")

	// Groups are read past the first page, for an id and for a name.
	groupPageSize = 1
	t.Cleanup(func() { groupPageSize = 1000 })
	wantIn(t, "by id on page 2", l.done(t, "groups", "rename", id, "platform"), "Renamed group infra to platform")
	l.done(t, "groups", "create", "plat")
	wantIn(t, "by name on page 2", l.must(t, "groups", "members", "platform"), "platform has no members")
}

func TestGroupsRefuseBadArguments(t *testing.T) {
	l := admin(t)
	_, _, err := l.run(t, "", "groups", "members", "nope")
	wantErr(t, err, `no group named "nope"`)
	before := l.calls.Load()
	_, _, err = l.run(t, "", "groups", "add", "Everyone", "alice")
	wantErr(t, err, "user:<id> or service:<id>")
	if l.calls.Load() != before {
		t.Error("a malformed subject reached the server")
	}
}

// A group is named or given by id, and a name two groups share is refused
// rather than guessed.
func TestMatchGroup(t *testing.T) {
	groups := []*latchkeyv1.Group{
		{Id: "g1", Name: "platform", Source: latchkeyv1.GroupSource_GROUP_SOURCE_MANUAL},
		{Id: "g2", Name: "platform", Source: latchkeyv1.GroupSource_GROUP_SOURCE_DIRECTORY},
		{Id: "g3", Name: "Platform team"},
	}
	for ref, want := range map[string]string{"g2": "g2", "Platform team": "g3"} {
		if got, err := matchGroup(groups, ref); err != nil || got.GetId() != want {
			t.Errorf("matchGroup(%q) = %v, %v, want %s", ref, got, err, want)
		}
	}
	if _, err := matchGroup(groups, "platform"); err == nil || !strings.Contains(err.Error(), "g1, g2") {
		t.Errorf("matchGroup(platform) = %v, want it to name both ids", err)
	}
	if _, err := matchGroup(groups, "team"); err == nil {
		t.Error("matchGroup matched part of a name")
	}
}
