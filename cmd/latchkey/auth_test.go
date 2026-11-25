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
	want := contexts.Target{Server: l.url, Tenant: "acme", AuthProfile: "prod"}
	if current.Name != "prod" || current.Target != want {
		t.Fatalf("current context = %+v, want prod %+v", current, want)
	}
	profile, err := auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}.Get("prod")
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

// A login whose context cannot be saved takes its token back out.
func TestLoginRollsBackTheToken(t *testing.T) {
	l := serve(t)
	// A directory where contexts.yaml should be makes every read fail.
	if err := os.MkdirAll(filepath.Join(l.config, "contexts.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, _, err := l.run(t, "derek\n", "auth", "login", "--server", l.url, "--context", "prod")
	wantErr(t, err, "contexts")
	if _, err := (auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}).Get("prod"); err == nil {
		t.Fatal("the token was kept after the context failed to save")
	}
}

// A login never overwrites a token another context still uses.
func TestLoginKeepsOtherContextsTokens(t *testing.T) {
	l := serve(t)
	l.seed(t)
	l.login(t, "prod", "derek", "acme")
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
	if old, err := registry.Resolve("prod-old"); err != nil || old.Target.AuthProfile != "prod" {
		t.Fatalf("prod-old = %+v, %v, want it still on profile prod", old, err)
	}
	doc, err := auth.Store{Path: filepath.Join(l.config, "credentials.yaml")}.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Profiles) != 2 {
		t.Fatalf("profiles = %v, want one per context", doc.Profiles)
	}
}

// Logging in to a context for another server drops the old server's tenant.
func TestLoginToAnotherServerDropsTheTenant(t *testing.T) {
	l := serve(t)
	other := serve(t)
	l.login(t, "prod", "derek", "acme")
	if _, status, err := l.run(t, "ops\n", "auth", "login", "--server", other.url, "--context", "prod"); err != nil {
		t.Fatalf("login: %v\n%s", err, status)
	}
	if out := l.must(t, "auth", "status"); strings.Contains(out, "acme") {
		t.Fatalf("status after moving servers =\n%s", out)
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
	record("tenants", "ensure", "initech")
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
	l.must(t, "context", "add", "moved", "--server", redirect.URL, "--tenant", "acme", "--auth-profile", "prod")
	if _, _, err := l.run(t, "", "--context", "moved", "explain", "user:derek"); err == nil {
		t.Fatal("a redirected call succeeded")
	}
	if leaked.Load() {
		t.Fatal("the token followed the redirect")
	}
}
