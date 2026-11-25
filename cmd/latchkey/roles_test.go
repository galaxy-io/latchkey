package main

import (
	"strings"
	"testing"
)

func TestRoles(t *testing.T) {
	l := admin(t)
	wantIn(t, "list", l.must(t, "--layout", "plain", "roles", "list"), "admin", "creator", "viewer", "Built-in")

	status := l.done(t, "roles", "create", "editor", "--description", "Edits pipelines",
		"--allow", "filament.pipeline:read", "--allow", "filament.pipeline:update")
	wantIn(t, "create", status, "Created role editor at revision")
	wantIn(t, "show", l.must(t, "--layout", "plain", "roles", "show", "editor"),
		"Edits pipelines", "filament.pipeline", "read", "update")
	wantIn(t, "list", l.must(t, "roles", "list"), "editor", "Edits pipelines")

	// update changes only what it is given.
	wantIn(t, "update", l.done(t, "roles", "update", "editor", "--description", "Reads and edits"), "Updated role editor at revision")
	wantIn(t, "show", l.must(t, "roles", "show", "editor"), "Reads and edits", "update")
	l.done(t, "roles", "update", "editor", "--allow", "filament.*:read")
	out := l.must(t, "roles", "show", "editor")
	if wantIn(t, "show", out, "Reads and edits", "filament.*"); strings.Contains(out, "update") {
		t.Fatalf("permissions were not replaced:\n%s", out)
	}

	_, _, err := l.run(t, "", "roles", "delete", "editor")
	wantErr(t, err, "rerun with --force")
	wantIn(t, "delete", l.done(t, "roles", "delete", "editor", "--force"), "Deleted role editor at revision")
	if out := l.must(t, "roles", "list"); strings.Contains(out, "editor") {
		t.Fatalf("list after delete =\n%s", out)
	}
	_, _, err = l.run(t, "", "roles", "show", "editor")
	wantErr(t, err, "not_found")
}

func TestRolesRefuseBadPermissions(t *testing.T) {
	l := admin(t)
	before := l.calls.Load()
	for _, allow := range []string{"filament.pipeline", "filament.pipeline:approve", ":read"} {
		_, _, err := l.run(t, "", "roles", "create", "editor", "--allow", allow)
		wantErr(t, err, "KIND:ACTION")
	}
	_, _, err := l.run(t, "", "roles", "create", "editor")
	wantErr(t, err, `"allow" not set`)
	if l.calls.Load() != before {
		t.Error("a malformed role reached the server")
	}
}
