package main

import (
	"strings"
	"testing"
)

// admin signs in as derek, acme's Admin, on a seeded server.
func admin(t *testing.T) latchkey {
	t.Helper()
	l := serve(t)
	l.seed(t)
	l.login(t, "acme", "derek", "acme")
	return l
}

// wantIn fails the test unless text holds every part of want.
func wantIn(t *testing.T, what, text string, want ...string) {
	t.Helper()
	for _, part := range want {
		if !strings.Contains(text, part) {
			t.Fatalf("%s missing %q:\n%s", what, part, text)
		}
	}
}

func TestMembers(t *testing.T) {
	l := admin(t)
	status := l.done(t, "members", "add", "user:alice", "--name", "Alice Park", "--email", "alice@example.com")
	wantIn(t, "add", status, "Added member user:alice at revision")

	out := l.must(t, "--layout", "plain", "members", "list")
	wantIn(t, "list", out, "user:alice", "Alice Park", "alice@example.com", "Manual", "Active", "user:derek")
	out = l.must(t, "members", "list", "--search", "park")
	if wantIn(t, "search", out, "user:alice"); strings.Contains(out, "user:derek") {
		t.Fatalf("search for park =\n%s", out)
	}

	wantIn(t, "deactivate", l.done(t, "members", "deactivate", "user:alice"), "Deactivated member user:alice at revision")
	wantIn(t, "list", l.must(t, "members", "list", "--search", "alice"), "Deactivated")
	wantIn(t, "explain", l.must(t, "explain", "user:alice"), "known, deactivated")
	wantIn(t, "activate", l.done(t, "members", "activate", "user:alice"), "Activated member user:alice at revision")
	wantIn(t, "explain", l.must(t, "explain", "user:alice"), "known, active")

	// update changes only the flags it is given, and an empty one clears.
	wantIn(t, "update", l.done(t, "members", "update", "user:alice", "--name", "Alice P."), "Updated member user:alice at revision")
	wantIn(t, "list", l.must(t, "members", "list", "--search", "alice"), "Alice P.", "alice@example.com")
	l.done(t, "members", "update", "user:alice", "--email", "")
	if out := l.must(t, "members", "list", "--search", "alice"); !strings.Contains(out, "Alice P.") || strings.Contains(out, "alice@example.com") {
		t.Fatalf("after clearing the email =\n%s", out)
	}
}

func TestMembersRefuseBadArguments(t *testing.T) {
	l := admin(t)
	before := l.calls.Load()
	for _, args := range [][]string{
		{"members", "add", "alice"},
		{"members", "deactivate", "group:platform"},
		{"members", "activate", "user:"},
		{"members", "update", "alice", "--name", "Alice"},
	} {
		_, _, err := l.run(t, "", args...)
		wantErr(t, err, "user:<id> or service:<id>")
	}
	_, _, err := l.run(t, "", "members", "update", "user:alice")
	wantErr(t, err, "pass --name or --email")
	if l.calls.Load() != before {
		t.Error("a malformed subject reached the server")
	}
}

// Managing a tenant needs its Admin. The server refuses anyone else and the
// CLI passes the refusal through.
func TestManagementNeedsAnAdmin(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "alice", "alice", "acme")
	for _, args := range [][]string{
		{"members", "list"},
		{"groups", "create", "platform"},
		{"bindings", "list"},
		{"roles", "create", "editor", "--allow", "filament.pipeline:read"},
	} {
		_, _, err := l.run(t, "", args...)
		wantErr(t, err, "permission_denied")
	}
}

// Every list pages the way audit does, and its hint, arguments included,
// shows the next page.
func TestListsPage(t *testing.T) {
	l := admin(t)
	l.done(t, "members", "add", "user:alice")
	l.done(t, "groups", "create", "platform")
	l.done(t, "groups", "add", "platform", "user:alice", "user:derek")
	for _, args := range [][]string{
		{"members", "list", "--limit", "1"},
		{"groups", "members", "platform", "--limit", "1"},
	} {
		first := l.must(t, args...)
		_, hint, found := strings.Cut(first, "run `")
		hint, _, closed := strings.Cut(hint, "`")
		want := "latchkey " + strings.Join(args, " ") + " --next "
		if !found || !closed || !strings.HasPrefix(hint, want) {
			t.Fatalf("a first page of one =\n%s\nwant a hint starting %q", first, want)
		}
		second := l.must(t, strings.Fields(hint)[1:]...)
		if second == first || !strings.Contains(second, "user:") {
			t.Fatalf("page 1 =\n%s\npage 2 =\n%s", first, second)
		}
	}
}
