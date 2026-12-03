package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/auth"
)

func TestTenantsEnsure(t *testing.T) {
	l := serve(t)
	l.login(t, "ops", "ops", "")
	if _, status, err := l.run(t, "", "tenants", "ensure", "acme", "--admin", "user:derek"); err != nil || !strings.Contains(status, "Created tenant acme") {
		t.Fatalf("first ensure: %v\n%s", err, status)
	}
	if _, status, err := l.run(t, "", "tenants", "ensure", "acme", "--admin", "user:someone-else"); err != nil || !strings.Contains(status, "Tenant acme already exists") {
		t.Fatalf("second ensure: %v\n%s", err, status)
	}

	// The tenant took derek as its Admin, so he may now read its log.
	l.login(t, "derek", "derek", "acme")
	if out := l.must(t, "audit"); !strings.Contains(out, "service:ops") {
		t.Fatalf("acme's audit log =\n%s\nwant the ensure by service:ops", out)
	}
	_, _, err := l.run(t, "", "tenants", "ensure", "initech", "--admin", "user:derek")
	wantErr(t, err, "may not call")
}

// An operator's ensure binds --admin to a tenant that exists with no Admin,
// and says so.
func TestTenantsEnsureBindsAnAdmin(t *testing.T) {
	l := serve(t)
	tenants := latchkeyv1connect.NewTenantServiceClient(http.DefaultClient, l.url)
	bare := connect.NewRequest(&latchkeyv1.EnsureTenantRequest{Tenant: "initech"})
	bare.Header().Set("Authorization", "Bearer ops")
	if _, err := tenants.EnsureTenant(t.Context(), bare); err != nil {
		t.Fatal(err)
	}
	l.login(t, "ops", "ops", "")
	if _, status, err := l.run(t, "", "tenants", "ensure", "initech", "--admin", "user:derek"); err != nil || !strings.Contains(status, "Bound user:derek as Admin of tenant initech at revision 2") {
		t.Fatalf("ensure: %v\n%s", err, status)
	}
	if _, status, err := l.run(t, "", "tenants", "ensure", "initech", "--admin", "user:someone-else"); err != nil || !strings.Contains(status, "Tenant initech already exists") {
		t.Fatalf("a second ensure: %v\n%s", err, status)
	}
}

// Every management call needs an Admin, so --admin is required.
func TestTenantsEnsureRequiresAnAdmin(t *testing.T) {
	l := serve(t)
	l.login(t, "ops", "ops", "")
	before := l.calls.Load()
	_, _, err := l.run(t, "", "tenants", "ensure", "acme")
	wantErr(t, err, `"admin" not set`)
	if l.calls.Load() != before {
		t.Error("an ensure without an Admin reached the server")
	}
}

func TestTenantsEnsureRefusesABadAdmin(t *testing.T) {
	l := serve(t)
	l.login(t, "ops", "ops", "")
	before := l.calls.Load()
	for _, admin := range []string{"derek", "user:", "robot:derek"} {
		_, _, err := l.run(t, "", "tenants", "ensure", "acme", "--admin", admin)
		wantErr(t, err, "user:<id> or service:<id>")
	}
	if l.calls.Load() != before {
		t.Error("a malformed admin reached the server")
	}
}

func TestExplain(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "prod", "derek", "acme")

	out := l.must(t, "--layout", "plain", "explain", "user:derek")
	for _, want := range []string{"user:derek", "acme", "admin", "Tenant"} {
		if !strings.Contains(out, want) {
			t.Errorf("explain missing %q:\n%s", want, out)
		}
	}

	if !strings.Contains(out, "group:Everyone") {
		t.Errorf("explain does not name the Everyone group:\n%s", out)
	}
	out = l.must(t, "explain", "user:derek", "filament.pipeline", "update", "p1")
	if !strings.Contains(out, "Allowed: update on filament.pipeline p1, by admin for user:derek.") {
		t.Errorf("derek's update decision =\n%s", out)
	}
	out = l.must(t, "explain", "user:alice", "filament.pipeline", "update", "p1")
	for _, want := range []string{"Denied", "no binding", "not known"} {
		if !strings.Contains(out, want) {
			t.Errorf("alice's update decision missing %q:\n%s", want, out)
		}
	}
}

func TestExplainRefusesBadArguments(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "prod", "derek", "acme")
	before := l.calls.Load()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"explain", "derek"}, "user:<id> or service:<id>"},
		{[]string{"explain", "user:derek", "filament.pipeline"}, "a kind and an action"},
		{[]string{"explain", "user:derek", "filament.pipeline", "approve"}, "action must be one of read, create, update, delete, invoke or use"},
	} {
		_, _, err := l.run(t, "", tc.args...)
		wantErr(t, err, tc.want)
	}
	if l.calls.Load() != before {
		t.Error("a malformed explain reached the server")
	}
}

// Tenant-scoped commands act on the context's tenant, and a context with
// none is refused before any call.
func TestTenantComesFromTheContext(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "ops", "ops", "")
	before := l.calls.Load()
	_, _, err := l.run(t, "", "explain", "user:derek")
	profile := l.profile(t, "ops")
	wantErr(t, err, `context "ops" has no tenant`, "--auth-profile "+profile)
	if l.calls.Load() != before {
		t.Error("a call without a tenant reached the server")
	}
	// The suggested fix keeps the context logged in.
	l.must(t, "context", "add", "ops", "--server", l.url, "--tenant", "acme", "--force", "--auth-profile", profile)
	if out := l.must(t, "auth", "status"); !strings.Contains(out, "stored") || !strings.Contains(out, "acme") {
		t.Errorf("status after setting the tenant =\n%s", out)
	}

	// alice is in acme but is not its Admin.
	l.login(t, "alice", "alice", "acme")
	_, _, err = l.run(t, "", "explain", "user:derek")
	wantErr(t, err, "permission")
}

func TestAudit(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "prod", "derek", "acme")
	out := l.must(t, "--layout", "plain", "audit")
	if !strings.Contains(out, "service:ops") || !strings.Contains(out, "acme") {
		t.Fatalf("audit =\n%s", out)
	}
	if out := l.must(t, "audit", "--actor", "user:nobody"); !strings.Contains(out, "No audit entries") {
		t.Errorf("audit filtered to nobody =\n%s", out)
	}
	if out := l.must(t, "audit", "--since", "1h"); !strings.Contains(out, "service:ops") {
		t.Errorf("audit --since 1h =\n%s", out)
	}
	_, _, err := l.run(t, "", "audit", "--since", "yesterday")
	wantErr(t, err, "--since")
	_, _, err = l.run(t, "", "audit", "--instance")
	wantErr(t, err, "may not call")

	l.login(t, "ops", "ops", "")
	if out := l.must(t, "audit", "--instance"); !strings.Contains(out, "service:filament") {
		t.Errorf("instance audit =\n%s\nwant filament's registration", out)
	}
}

// The next-page hint is a command that runs, shows the next page, and keeps
// the --since window where the first page put it.
func TestAuditPages(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "ops", "ops", "")
	first := l.must(t, "audit", "--instance", "--limit", "1", "--since", "1h")
	_, hint, found := strings.Cut(first, "run `")
	hint, _, closed := strings.Cut(hint, "`")
	if !found || !closed {
		t.Fatalf("a first page of one =\n%s\nwant a next-page hint", first)
	}
	args := strings.Fields(hint)
	if args[0] != "latchkey" || !strings.Contains(hint, "--instance --limit 1 --since 20") {
		t.Fatalf("hint = %q, want the same flags with --since fixed", hint)
	}
	second := l.must(t, args[1:]...)
	if second == first || !strings.Contains(second, "domain.owner") || strings.Contains(first, "domain.owner") {
		t.Fatalf("page 1 =\n%s\npage 2 =\n%s", first, second)
	}
	_, _, err := l.run(t, "", "audit", "--instance", "--limit", "0")
	wantErr(t, err, "--limit must be at least 1")

	// An explicit false stays false, so the hint reads the same log.
	l.login(t, "derek", "derek", "acme")
	out := l.must(t, "audit", "--instance=false", "--limit", "1")
	if !strings.Contains(out, "--instance=false --limit 1 --next") {
		t.Fatalf("tenant page =\n%s\nwant a hint that keeps --instance=false", out)
	}
}

func TestParseBack(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Time{
		"24h":                  now.Add(-24 * time.Hour),
		"2026-11-01T00:00:00Z": time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
	} {
		if got, err := parseBack("since", value, now); err != nil || !got.Equal(want) {
			t.Errorf("parseBack(%q) = %v, %v, want %v", value, got, err, want)
		}
	}
	if _, err := parseBack("since", "yesterday", now); err == nil {
		t.Error("parseBack(yesterday) succeeded")
	}
}

func TestShellQuote(t *testing.T) {
	for value, want := range map[string]string{
		"user:alice": "user:alice",
		"a b":        "'a b'",
		"$HOME":      "'$HOME'",
		"it's":       `'it'\''s'`,
	} {
		if got := shellQuote(value); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", value, got, want)
		}
	}
}

// A token the server does not accept says how to fix it, which depends on
// where the token came from.
func TestUnauthenticated(t *testing.T) {
	l := serve(t)
	l.seed(t)
	if err := (auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}).Put("stale", auth.Profile{Token: "expired"}); err != nil {
		t.Fatal(err)
	}
	l.must(t, "context", "add", "prod", "--server", l.url, "--tenant", "acme", "--auth-profile", "stale")
	_, _, err := l.run(t, "", "--context", "prod", "explain", "user:derek")
	wantErr(t, err, "did not accept the token for context prod", "latchkey auth login --server "+l.url+" --context prod")

	l.login(t, "prod", "derek", "acme")
	t.Setenv("LATCHKEY_TOKEN", "expired")
	_, _, err = l.run(t, "", "explain", "user:derek")
	wantErr(t, err, "did not accept the token in LATCHKEY_TOKEN, so refresh or unset it")

	// LATCHKEY_TOKEN wins over the stored token.
	t.Setenv("LATCHKEY_TOKEN", "alice")
	_, _, err = l.run(t, "", "explain", "user:derek")
	wantErr(t, err, "permission")
}
