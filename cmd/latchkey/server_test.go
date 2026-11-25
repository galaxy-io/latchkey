package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/contexts"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
	"github.com/galaxy-io/latchkey/server"
)

// callers is the test authenticator: a bearer token is the caller's name.
type callers map[string]identity.Caller

func (c callers) Authenticate(_ context.Context, h http.Header) (identity.Caller, error) {
	caller, ok := c[strings.TrimPrefix(h.Get("Authorization"), "Bearer ")]
	if !ok {
		return identity.Caller{}, errors.New("unknown token")
	}
	return caller, nil
}

// ops is the operator and filament owns the filament domain. derek is
// acme's Admin once seeded, and alice is in acme with no rights.
var known = callers{
	"ops":      {Subject: engine.Subject{Type: engine.Service, ID: "ops"}},
	"filament": {Subject: engine.Subject{Type: engine.Service, ID: "filament"}},
	"derek":    {Subject: engine.Subject{Type: engine.User, ID: "derek"}, Tenant: "acme"},
	"alice":    {Subject: engine.Subject{Type: engine.User, ID: "alice"}, Tenant: "acme"},
	// derek again, with a token that no output would otherwise contain.
	"tok-7f3a9c": {Subject: engine.Subject{Type: engine.User, ID: "derek"}, Tenant: "acme"},
}

// latchkey is a real Latchkey serving over HTTP from SQLite, and a config
// directory for the CLI to keep its contexts and credentials in.
type latchkey struct {
	url    string
	config string
	// calls counts the requests that reached the server.
	calls *atomic.Int64
}

// serve starts Latchkey with ops as its operator. The CLI's environment is
// cleared so the developer's own cannot leak in.
func serve(t *testing.T) latchkey {
	t.Helper()
	t.Setenv("LATCHKEY_TOKEN", "")
	t.Setenv("LATCHKEY_LAYOUT", "")
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	authority := server.Authority{
		Owners:    map[string]engine.Subject{"filament": known["filament"].Subject},
		Operators: []engine.Subject{known["ops"].Subject},
	}
	srv, err := server.New(t.Context(), store, known, authority)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.Mount(mux)
	calls := &atomic.Int64{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return latchkey{url: ts.URL, config: filepath.Join(t.TempDir(), "latchkey"), calls: calls}
}

// seed registers filament.pipeline and creates acme with derek as its
// Admin.
func (l latchkey) seed(t *testing.T) {
	t.Helper()
	domains := latchkeyv1connect.NewDomainServiceClient(http.DefaultClient, l.url)
	register := connect.NewRequest(&latchkeyv1.RegisterDomainRequest{
		Domain:  "filament",
		Version: "1.0.0",
		Kinds: []*latchkeyv1.Kind{{
			Name:           "filament.pipeline",
			Actions:        []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ, latchkeyv1.Action_ACTION_UPDATE},
			ResourceScoped: true,
		}},
	})
	register.Header().Set("Authorization", "Bearer filament")
	if _, err := domains.RegisterDomain(t.Context(), register); err != nil {
		t.Fatal(err)
	}
	tenants := latchkeyv1connect.NewTenantServiceClient(http.DefaultClient, l.url)
	ensure := connect.NewRequest(&latchkeyv1.EnsureTenantRequest{
		Tenant:     "acme",
		FirstAdmin: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "derek"},
	})
	ensure.Header().Set("Authorization", "Bearer ops")
	if _, err := tenants.EnsureTenant(t.Context(), ensure); err != nil {
		t.Fatal(err)
	}
}

// run runs the CLI with stdin as its input and returns what it wrote.
func (l latchkey) run(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, status bytes.Buffer
	app := cliApp{
		stdin:       strings.NewReader(stdin),
		stdout:      &out,
		stderr:      &status,
		contextPath: filepath.Join(l.config, "contexts.yaml"),
	}
	err = app.run(t.Context(), args)
	return out.String(), status.String(), err
}

// must runs the CLI and fails the test on an error.
func (l latchkey) must(t *testing.T, args ...string) string {
	t.Helper()
	out, status, err := l.run(t, "", args...)
	if err != nil {
		t.Fatalf("latchkey %s: %v\n%s", strings.Join(args, " "), err, status)
	}
	return out
}

// done runs the CLI, fails the test on an error, and returns the status
// line a write prints.
func (l latchkey) done(t *testing.T, args ...string) string {
	t.Helper()
	_, status, err := l.run(t, "", args...)
	if err != nil {
		t.Fatalf("latchkey %s: %v\n%s", strings.Join(args, " "), err, status)
	}
	return status
}

// login signs in as token, into a context named name working in tenant.
func (l latchkey) login(t *testing.T, name, token, tenant string) {
	t.Helper()
	args := []string{"auth", "login", "--server", l.url, "--context", name}
	if tenant != "" {
		args = append(args, "--tenant", tenant)
	}
	if _, status, err := l.run(t, token+"\n", args...); err != nil {
		t.Fatalf("login as %s: %v\n%s", token, err, status)
	}
}

// profile is the auth profile context name uses.
func (l latchkey) profile(t *testing.T, name string) string {
	t.Helper()
	registry := contexts.NewRegistry(contexts.Store{Path: filepath.Join(l.config, "contexts.yaml")})
	named, err := registry.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	return named.Target.AuthProfile
}

// wantErr fails the test unless err mentions every part of want.
func wantErr(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want it to mention %q", want)
	}
	for _, part := range want {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("err = %v, want it to mention %q", err, part)
		}
	}
}
