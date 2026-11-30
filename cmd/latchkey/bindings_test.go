package main

import (
	"strings"
	"testing"
)

// The round trip an Admin makes: a member in a group, the group bound on one
// resource, and explain agreeing until the binding is removed.
func TestBindingsRoundTrip(t *testing.T) {
	l := admin(t)
	l.done(t, "members", "add", "user:alice")
	l.done(t, "groups", "create", "platform")
	l.done(t, "groups", "add", "platform", "user:alice")
	l.done(t, "roles", "create", "editor", "--allow", "filament.pipeline:read", "--allow", "filament.pipeline:update")
	check := []string{"explain", "user:alice", "filament.pipeline", "update", "p1"}
	wantIn(t, "before", l.must(t, check...), "Denied")

	status := l.done(t, "bindings", "add", "editor", "group:platform", "filament.pipeline", "p1")
	wantIn(t, "add", status, "Added binding editor for group:platform on filament.pipeline p1 at revision")
	wantIn(t, "after", l.must(t, check...), "Allowed: update on filament.pipeline p1, by editor for group:platform.")

	out := l.must(t, "--layout", "plain", "bindings", "list")
	wantIn(t, "list", out, "editor", "group:platform", "filament.pipeline p1", "user:derek", "admin", "Tenant")
	for _, filter := range [][]string{
		{"--member", "group:platform"},
		{"--role", "editor"},
		{"filament.pipeline", "p1"},
	} {
		out := l.must(t, append([]string{"bindings", "list"}, filter...)...)
		// derek's own admin binding is filtered out. He still shows as the
		// one who granted the editor binding.
		if wantIn(t, "filtered list", out, "group:platform"); strings.Contains(out, "admin") {
			t.Errorf("bindings list %v =\n%s", filter, out)
		}
	}

	// Removing names the binding as adding did, asks first, and leaves the
	// same role on another resource alone.
	l.done(t, "bindings", "add", "editor", "group:platform", "filament.pipeline", "p2")
	remove := []string{"bindings", "remove", "editor", "group:platform", "filament.pipeline", "p1"}
	_, _, err := l.run(t, "", remove...)
	wantErr(t, err, "rerun with --force")
	wantIn(t, "remove", l.done(t, append(remove, "--force")...), "Removed binding editor for group:platform on filament.pipeline p1 at revision")
	wantIn(t, "after remove", l.must(t, check...), "Denied")
	wantIn(t, "p2 after remove", l.must(t, "explain", "user:alice", "filament.pipeline", "update", "p2"), "Allowed")
	_, _, err = l.run(t, "", append(remove, "--force")...)
	wantErr(t, err, "no binding gives editor to group:platform on filament.pipeline p1")
}

// Without a kind and id, a binding covers the whole tenant.
func TestBindingsTenantWide(t *testing.T) {
	l := admin(t)
	l.done(t, "members", "add", "user:alice")
	wantIn(t, "add", l.done(t, "bindings", "add", "creator", "user:alice"), "Added binding creator for user:alice on the tenant at revision")
	wantIn(t, "list", l.must(t, "--layout", "plain", "bindings", "list", "--member", "user:alice"), "creator", "Tenant")
	wantIn(t, "remove", l.done(t, "bindings", "remove", "creator", "user:alice", "--force"), "Removed binding creator for user:alice on the tenant")
}

// remove takes away exactly the binding it names: not the same role on a
// resource when it names the tenant, and not a user's when it names a
// service of the same id.
func TestBindingsRemoveMatchesExactly(t *testing.T) {
	l := admin(t)
	l.done(t, "members", "add", "user:alice")
	l.done(t, "bindings", "add", "creator", "user:alice", "filament.pipeline", "p1")
	for _, args := range [][]string{
		{"creator", "user:alice"},
		{"creator", "service:alice", "filament.pipeline", "p1"},
		{"viewer", "user:alice", "filament.pipeline", "p1"},
		{"creator", "user:alice", "filament.pipeline", "p2"},
	} {
		_, _, err := l.run(t, "", append([]string{"bindings", "remove", "--force"}, args...)...)
		wantErr(t, err, "no binding gives")
	}
	wantIn(t, "p1 kept", l.must(t, "bindings", "list", "--member", "user:alice"), "filament.pipeline p1")
}

func TestBindingsRefuseBadArguments(t *testing.T) {
	l := admin(t)
	before := l.calls.Load()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"bindings", "add", "", "user:alice"}, "the role is empty"},
		{[]string{"bindings", "remove", "", "user:alice", "--force"}, "the role is empty"},
		{[]string{"bindings", "add", "editor", "alice"}, "user:<id>, service:<id> or group:<name>"},
		{[]string{"bindings", "add", "editor", "group:"}, "user:<id>, service:<id> or group:<name>"},
		{[]string{"bindings", "add", "editor", "user:alice", "filament.pipeline"}, "a resource needs a kind and an id"},
		{[]string{"bindings", "list", "--member", "derek"}, "user:<id>, service:<id> or group:<name>"},
		{[]string{"bindings", "list", "filament.pipeline"}, "a resource needs a kind and an id"},
	} {
		_, _, err := l.run(t, "", tc.args...)
		wantErr(t, err, tc.want)
	}
	if l.calls.Load() != before {
		t.Error("a malformed binding reached the server")
	}
	_, _, err := l.run(t, "", "bindings", "add", "editor", "group:nope")
	wantErr(t, err, `no group named "nope"`)
}
