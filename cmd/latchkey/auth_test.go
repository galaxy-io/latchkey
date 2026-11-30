package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/galaxy-io/latchkey/cmd/internal/cli/auth"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/contexts"
)

// A login is verified against the server before anything is kept, so a bad
// token leaves no context and no credentials behind.
func TestLoginVerifiesBeforeSaving(t *testing.T) {
	l := serve(t)
	_, _, err := l.run(t, "bogus\n", "auth", "login", "--server", l.url, "--tenant", "acme")
	wantErr(t, err, "did not accept the token")
	for _, name := range []string{"contexts.yaml", "credentials.yaml"} {
		if _, err := os.Stat(filepath.Join(l.config, name)); !os.IsNotExist(err) {
			t.Errorf("%s exists after a failed login: %v", name, err)
		}
	}
}

func TestLoginRefusesABadServer(t *testing.T) {
	l := serve(t)
	_, _, err := l.run(t, "derek\n", "auth", "login", "--server", "latchkey.example.com")
	wantErr(t, err, "--server must be an absolute HTTP(S) URL")
	if n := l.calls.Load(); n != 0 {
		t.Errorf("%d calls reached the server", n)
	}
}

// A login stores the token apart from the context, owner-only, and selects
// the context it made.
func TestLoginSavesAndSelects(t *testing.T) {
	l := serve(t)
	l.login(t, "prod", "derek", "acme")

	current, err := contexts.NewRegistry(contexts.Store{Path: filepath.Join(l.config, "contexts.yaml")}).Resolve("")
	if err != nil {
		t.Fatal(err)
	}
	want := contexts.Target{Server: l.url, Tenant: "acme", AuthProfile: current.Target.AuthProfile}
	if current.Name != "prod" || current.Target != want || want.AuthProfile == "" {
		t.Fatalf("current context = %+v, want prod on %s in acme with a profile", current, l.url)
	}
	profile, err := auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}.Get(want.AuthProfile)
	if err != nil || profile.Token != "derek" {
		t.Fatalf("stored profile = %+v, %v", profile, err)
	}
	raw, err := os.ReadFile(filepath.Join(l.config, "contexts.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "derek") {
		t.Errorf("contexts.yaml holds the token:\n%s", raw)
	}
}

func TestLoginTakesTheTokenFromAFlag(t *testing.T) {
	l := serve(t)
	l.must(t, "auth", "login", "--server", l.url, "--context", "prod", "--token", "derek", "--tenant", "acme")
	if out := l.must(t, "auth", "status"); !strings.Contains(out, "stored") {
		t.Fatalf("status =\n%s", out)
	}
}

// Logging in again to refresh a token keeps the context's tenant.
func TestLoginAgainKeepsTheTenant(t *testing.T) {
	l := serve(t)
	l.login(t, "prod", "derek", "acme")
	l.login(t, "prod", "derek", "")
	out := l.must(t, "context", "list")
	if !strings.Contains(out, "acme") {
		t.Fatalf("list after a second login =\n%s", out)
	}
}

// Without --context, a login names its context after the server and reuses
// that context on the next login to the same server.
func TestLoginNamesTheContextAfterTheServer(t *testing.T) {
	l := serve(t)
	for range 2 {
		if _, status, err := l.run(t, "ops\n", "auth", "login", "--server", l.url); err != nil {
			t.Fatalf("login: %v\n%s", err, status)
		}
	}
	host, err := url.Parse(l.url)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.ReplaceAll(host.Host, ":", "-")
	if got := strings.TrimSpace(l.must(t, "context", "current")); got != name {
		t.Fatalf("current context = %q, want %q", got, name)
	}
	if out := l.must(t, "--layout", "plain", "context", "list"); strings.Count(out, name) != 1 {
		t.Fatalf("list =\n%s\nwant one %s context", out, name)
	}
}

func TestServerContextName(t *testing.T) {
	for raw, want := range map[string]string{
		"https://latchkey.example.com":  "latchkey.example.com",
		"http://localhost:8080":         "localhost-8080",
		"https://example.com/latchkey/": "example.com-latchkey",
	} {
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := serverContextName(parsed); got != want {
			t.Errorf("serverContextName(%s) = %q, want %q", raw, got, want)
		}
	}
}

func TestStatus(t *testing.T) {
	l := serve(t)
	l.login(t, "prod", "derek", "acme")
	out := l.must(t, "auth", "status")
	for _, want := range []string{"prod", l.url, "acme", "stored"} {
		if !strings.Contains(out, want) {
			t.Errorf("status missing %q:\n%s", want, out)
		}
	}

	t.Setenv("LATCHKEY_TOKEN", "alice")
	if out := l.must(t, "auth", "status"); !strings.Contains(out, "from LATCHKEY_TOKEN") {
		t.Errorf("status with LATCHKEY_TOKEN =\n%s", out)
	}
	if n := l.calls.Load(); n != 1 {
		t.Errorf("%d calls reached the server, want only the login's", n)
	}
}

// Logging out drops the token, and the next command is refused before it
// reaches the server.
func TestLogout(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "prod", "derek", "acme")
	l.must(t, "auth", "logout")
	if out := l.must(t, "auth", "status"); !strings.Contains(out, "not logged in") {
		t.Errorf("status after logout =\n%s", out)
	}
	before := l.calls.Load()
	_, _, err := l.run(t, "", "explain", "user:derek")
	wantErr(t, err, "not logged in", "latchkey auth login")
	if l.calls.Load() != before {
		t.Error("a call reached the server without a token")
	}
	_, _, err = l.run(t, "", "auth", "logout")
	wantErr(t, err, "holds no credentials")
}

// A login whose context cannot be saved takes its token back out. A name
// the registry refuses fails only once the token is stored.
func TestLoginRollsBackTheToken(t *testing.T) {
	l := serve(t)
	l.login(t, "prod", "derek", "acme")
	_, _, err := l.run(t, "alice\n", "auth", "login", "--server", l.url, "--context=bad name")
	wantErr(t, err, `context name "bad name"`)
	doc, err := auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Profiles) != 1 || doc.Profiles[l.profile(t, "prod")].Token != "derek" {
		t.Fatalf("profiles after a failed save = %v, want only prod's", doc.Profiles)
	}
}

// Moving a context whose profile another context shares leaves that
// context its token.
func TestLoginToAnotherServerKeepsASharedProfile(t *testing.T) {
	l := serve(t)
	l.seed(t)
	other := serve(t)
	l.login(t, "prod", "derek", "acme")
	l.must(t, "context", "add", "prod-b", "--server", l.url, "--tenant", "acme", "--auth-profile", l.profile(t, "prod"))
	if _, status, err := l.run(t, "ops\n", "auth", "login", "--server", other.url, "--context", "prod"); err != nil {
		t.Fatalf("login: %v\n%s", err, status)
	}
	l.must(t, "--context", "prod-b", "explain", "user:alice")
}

// A login never overwrites a token another context still uses.
func TestLoginKeepsOtherContextsTokens(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "prod", "derek", "acme")
	original := l.profile(t, "prod")
	l.must(t, "context", "rename", "prod", "prod-old")
	l.login(t, "prod", "alice", "acme")

	// prod-old still sends derek's token, so it may explain someone else,
	// and prod sends alice's, which may not.
	l.must(t, "--context", "prod-old", "explain", "user:bob")
	_, _, err := l.run(t, "", "--context", "prod", "explain", "user:bob")
	wantErr(t, err, "permission")

	// Logging in again to prod-old replaces its own token in place.
	l.login(t, "prod-old", "derek", "acme")
	registry := contexts.NewRegistry(contexts.Store{Path: filepath.Join(l.config, "contexts.yaml")})
	if old, err := registry.Resolve("prod-old"); err != nil || old.Target.AuthProfile != original {
		t.Fatalf("prod-old = %+v, %v, want it still on profile %s", old, err, original)
	}
	doc, err := auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Profiles) != 2 {
		t.Fatalf("profiles = %v, want one per context", doc.Profiles)
	}
}

// Logging in to a context for another server drops the old server's tenant
// and stores the token under a fresh profile, so a command still reading the
// old server never pairs it with the new token. The old profile goes.
func TestLoginToAnotherServer(t *testing.T) {
	l := serve(t)
	other := serve(t)
	l.login(t, "prod", "derek", "acme")
	original := l.profile(t, "prod")
	if _, status, err := l.run(t, "ops\n", "auth", "login", "--server", other.url, "--context", "prod"); err != nil {
		t.Fatalf("login: %v\n%s", err, status)
	}
	if out := l.must(t, "auth", "status"); strings.Contains(out, "acme") {
		t.Fatalf("status after moving servers =\n%s", out)
	}
	registry := contexts.NewRegistry(contexts.Store{Path: filepath.Join(l.config, "contexts.yaml")})
	moved, err := registry.Resolve("prod")
	if err != nil || moved.Target.Server != other.url || moved.Target.AuthProfile == original {
		t.Fatalf("prod = %+v, %v, want it on %s with a fresh profile", moved, err, other.url)
	}
	doc, err := auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := doc.Profiles[original]; kept || doc.Profiles[moved.Target.AuthProfile].Token != "ops" {
		t.Fatalf("profiles = %v, want only %s holding the new token", doc.Profiles, moved.Target.AuthProfile)
	}
}

// Two logins that read the registry at once, as two processes can, never
// pick the same new profile, so neither can store its token where the other
// saves its server.
func TestLoginProfilesNeverCollide(t *testing.T) {
	registry := contexts.NewRegistry(contexts.Store{Path: filepath.Join(t.TempDir(), "contexts.yaml")})
	if err := registry.Set("prod", contexts.Target{Server: "https://a.example.com", AuthProfile: "prod-a"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, first, second string }{
		{"prod", "https://b.example.com", "https://c.example.com"}, // moving prod two ways
		{"new", "https://b.example.com", "https://c.example.com"},  // a new context two ways
	} {
		first, err := loginProfile(registry, tc.name, tc.first)
		if err != nil {
			t.Fatal(err)
		}
		second, err := loginProfile(registry, tc.name, tc.second)
		if err != nil {
			t.Fatal(err)
		}
		if first == second || first == "prod-a" || second == "prod-a" {
			t.Errorf("logins of %s picked %q and %q", tc.name, first, second)
		}
	}
}

// A numbered context already made for this server is reused, not numbered
// again.
func TestAvailableServerContextName(t *testing.T) {
	registry := contexts.NewRegistry(contexts.Store{Path: filepath.Join(t.TempDir(), "contexts.yaml")})
	for name, server := range map[string]string{"x": "https://x.example.com", "x-2": "http://x.example.com"} {
		if err := registry.Set(name, contexts.Target{Server: server}); err != nil {
			t.Fatal(err)
		}
	}
	for server, want := range map[string]string{
		"https://x.example.com":      "x",
		"http://x.example.com":       "x-2",
		"https://x.example.com:8443": "x-3",
	} {
		if got, err := availableServerContextName(registry, "x", server); err != nil || got != want {
			t.Errorf("availableServerContextName(%s) = %q, %v, want %q", server, got, err, want)
		}
	}

	// A gap before a matching context does not hide it, and a new server
	// takes the gap.
	if err := registry.Delete("x-2"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Set("x-3", contexts.Target{Server: "https://x.example.com:8443"}); err != nil {
		t.Fatal(err)
	}
	for server, want := range map[string]string{
		"https://x.example.com:8443": "x-3",
		"http://x.example.com":       "x-2",
	} {
		if got, err := availableServerContextName(registry, "x", server); err != nil || got != want {
			t.Errorf("availableServerContextName(%s) = %q, %v, want %q", server, got, err, want)
		}
	}
}

// The token appears in no output or error, whether a call works or fails.
func TestTokenIsNeverPrinted(t *testing.T) {
	l := serve(t)
	l.seed(t)
	var seen []string
	record := func(args ...string) {
		out, status, err := l.run(t, "tok-7f3a9c\n", args...)
		seen = append(seen, out, status, fmt.Sprint(err))
	}
	record("auth", "login", "--server", l.url, "--context", "prod", "--tenant", "acme")
	record("auth", "status")
	record("explain", "user:derek")
	record("tenants", "ensure", "initech", "--admin", "user:derek")
	t.Setenv("LATCHKEY_TOKEN", "tok-7f3a9c-stale")
	record("auth", "status")
	record("explain", "user:derek")
	for _, text := range seen {
		if strings.Contains(text, "tok-7f3a9c") {
			t.Fatalf("output holds the token:\n%s", text)
		}
	}
}

// The token goes only to the context's server, never on through a redirect.
func TestTokenIsNotSentOnARedirect(t *testing.T) {
	l := serve(t)
	var leaked atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("Authorization") != "")
	}))
	t.Cleanup(elsewhere.Close)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirect.Close)

	l.login(t, "prod", "derek", "acme")
	l.must(t, "context", "add", "moved", "--server", redirect.URL, "--tenant", "acme", "--auth-profile", l.profile(t, "prod"))
	if _, _, err := l.run(t, "", "--context", "moved", "explain", "user:derek"); err == nil {
		t.Fatal("a redirected call succeeded")
	}
	if leaked.Load() {
		t.Fatal("the token followed the redirect")
	}
}
