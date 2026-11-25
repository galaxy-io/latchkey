package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/galaxy-io/latchkey/cmd/internal/cli/auth"
)

func TestContextLifecycle(t *testing.T) {
	l := serve(t)
	l.login(t, "prod", "derek", "acme")
	l.must(t, "context", "add", "staging", "--server", "http://localhost:8080", "--tenant", "acme-staging")

	out := l.must(t, "--layout", "plain", "context", "list")
	for _, want := range []string{"prod", l.url, "staging", "http://localhost:8080", "acme-staging"} {
		if !strings.Contains(out, want) {
			t.Errorf("list missing %q:\n%s", want, out)
		}
	}
	if got := strings.TrimSpace(l.must(t, "context", "current")); got != "prod" {
		t.Errorf("current = %q, want prod", got)
	}

	// --context selects for one invocation, and context <name> switches.
	if got := strings.TrimSpace(l.must(t, "--context", "staging", "context", "current")); got != "staging" {
		t.Errorf("current under --context = %q, want staging", got)
	}
	if _, status, err := l.run(t, "", "context", "staging"); err != nil || !strings.Contains(status, "Switched to context staging") {
		t.Fatalf("context staging: %v\n%s", err, status)
	}
	l.must(t, "context", "rename", "staging", "stage")
	if got := strings.TrimSpace(l.must(t, "context")); got != "stage" {
		t.Errorf("current after rename = %q, want stage", got)
	}

	_, _, err := l.run(t, "", "context", "delete", "stage")
	wantErr(t, err, "is the current context")
	l.must(t, "context", "use", "prod")
	l.must(t, "context", "delete", "stage")
	if out := l.must(t, "context", "list"); strings.Contains(out, "stage") {
		t.Errorf("list after delete =\n%s", out)
	}
}

func TestContextAdd(t *testing.T) {
	l := serve(t)
	_, _, err := l.run(t, "", "context", "add", "prod", "--server", l.url, "--auth-profile", "nope")
	wantErr(t, err, "no stored credentials")
	_, _, err = l.run(t, "", "context", "add", "prod")
	wantErr(t, err, `"server" not set`)

	l.must(t, "context", "add", "prod", "--server", l.url)
	// Replacing asks first, and a closed stdin is not a yes.
	_, _, err = l.run(t, "", "context", "add", "prod", "--server", "http://localhost:1")
	wantErr(t, err, "rerun with --force")
	if _, _, err := l.run(t, "n\n", "context", "add", "prod", "--server", "http://localhost:1"); err != nil {
		t.Fatal(err)
	}
	if out := l.must(t, "context", "list"); strings.Contains(out, "localhost:1") {
		t.Fatalf("a refused replace changed the context:\n%s", out)
	}
	l.must(t, "context", "add", "prod", "--server", "http://localhost:1", "--force")
	if out := l.must(t, "context", "list"); !strings.Contains(out, "localhost:1") {
		t.Fatalf("--force did not replace the context:\n%s", out)
	}
}

// Credentials go once no context uses them, and not before.
func TestDeleteRemovesUnusedCredentials(t *testing.T) {
	l := serve(t)
	l.login(t, "prod", "derek", "acme")
	profile := l.profile(t, "prod")
	l.must(t, "context", "add", "prod-copy", "--server", l.url, "--auth-profile", profile)
	l.login(t, "other", "alice", "acme")

	store := auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}
	l.must(t, "context", "delete", "prod")
	if _, err := store.Get(profile); err != nil {
		t.Fatalf("credentials still used by prod-copy were removed: %v", err)
	}
	l.must(t, "context", "delete", "prod-copy")
	if _, err := store.Get(profile); !errors.Is(err, auth.ErrProfileNotFound) {
		t.Fatalf("Get after the last delete = %v, want ErrProfileNotFound", err)
	}
}

func TestNoContext(t *testing.T) {
	l := serve(t)
	for _, args := range [][]string{{"context", "current"}, {"auth", "status"}, {"explain", "user:derek"}} {
		_, _, err := l.run(t, "", args...)
		wantErr(t, err, "no context", "latchkey auth login")
	}
	_, _, err := l.run(t, "", "--context", "nope", "explain", "user:derek")
	wantErr(t, err, `context "nope" does not exist`)
	if n := l.calls.Load(); n != 0 {
		t.Errorf("%d calls reached the server", n)
	}
}

func TestLayout(t *testing.T) {
	l := serve(t)
	l.must(t, "context", "add", "prod", "--server", l.url)
	if out := l.must(t, "context", "list"); !strings.Contains(out, "╭") {
		t.Errorf("default list is not boxed:\n%s", out)
	}
	t.Setenv("LATCHKEY_LAYOUT", "plain")
	if out := l.must(t, "context", "list"); strings.Contains(out, "╭") {
		t.Errorf("LATCHKEY_LAYOUT=plain list is boxed:\n%s", out)
	}
	if out := l.must(t, "--layout", "boxed", "context", "list"); !strings.Contains(out, "╭") {
		t.Errorf("--layout boxed did not win over the environment:\n%s", out)
	}
	_, _, err := l.run(t, "", "--layout", "fancy", "context", "list")
	wantErr(t, err, "layout must be boxed or plain")

	// A bad environment value is only an error when no flag overrides it.
	t.Setenv("LATCHKEY_LAYOUT", "fancy")
	l.must(t, "--layout", "plain", "context", "list")
	_, _, err = l.run(t, "", "context", "list")
	wantErr(t, err, "LATCHKEY_LAYOUT: layout must be boxed or plain")
}
