package latchkey

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
)

func tokenFile(t *testing.T, token string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// noParents satisfies enf.v1's resolve_parent requirement.
var noParents = WithParentResolver("filament.run", func(context.Context, string, string) (string, error) { return "", nil })

func TestServiceFromEnv(t *testing.T) {
	token := tokenFile(t, "t1")
	for name, tc := range map[string]struct {
		env      map[string]string
		identity bool
		mode     Mode
		tenants  bool   // Tenants is set
		err      string // part of the error, when it fails
	}{
		"no identity provider": {env: map[string]string{}, mode: ModeOff},
		"off":                  {env: map[string]string{"LATCHKEY_MODE": "off"}, identity: true, mode: ModeOff},
		"shadow": {
			env:      map[string]string{"LATCHKEY_MODE": "shadow", "LATCHKEY_ADDR": "http://latchkey", "LATCHKEY_TOKEN_FILE": token},
			identity: true, mode: ModeShadow, tenants: true,
		},
		"remote": {
			env:      map[string]string{"LATCHKEY_MODE": "remote", "LATCHKEY_ADDR": "http://latchkey", "LATCHKEY_TOKEN_FILE": token},
			identity: true, mode: ModeRemote, tenants: true,
		},
		"unset with an identity provider": {env: map[string]string{}, identity: true, err: "LATCHKEY_MODE"},
		"embedded": {
			env:      map[string]string{"LATCHKEY_MODE": "embedded"},
			identity: true, err: "embedded",
		},
		"remote with no token file": {
			env:      map[string]string{"LATCHKEY_MODE": "remote", "LATCHKEY_ADDR": "http://latchkey"},
			identity: true, err: "LATCHKEY_TOKEN_FILE",
		},
		"remote with an empty token file": {
			env:      map[string]string{"LATCHKEY_MODE": "remote", "LATCHKEY_ADDR": "http://latchkey", "LATCHKEY_TOKEN_FILE": tokenFile(t, " ")},
			identity: true, err: "empty",
		},
		"remote with a missing token file": {
			env:      map[string]string{"LATCHKEY_MODE": "remote", "LATCHKEY_ADDR": "http://latchkey", "LATCHKEY_TOKEN_FILE": filepath.Join(t.TempDir(), "none")},
			identity: true, err: "LATCHKEY_TOKEN_FILE",
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := ServiceFromEnv(enforceRegistration(t), env(tc.env), tc.identity)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("ServiceFromEnv: %v, want an error naming %s", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.Mode != tc.mode || (s.Tenants() != nil) != tc.tenants {
				t.Errorf("mode %v, tenants %v, want %v and %v", s.Mode, s.Tenants() != nil, tc.mode, tc.tenants)
			}
		})
	}
}

func TestServiceFromEnvNeedsARegistration(t *testing.T) {
	if _, err := ServiceFromEnv(nil, env(nil), false); err == nil {
		t.Error("no error without a Registration")
	}
}

// In off mode nothing talks to Latchkey: the interceptor needs no caller,
// Run returns at once and the product is ready.
func TestServiceOff(t *testing.T) {
	s, err := ServiceFromEnv(enforceRegistration(t), env(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Interceptor(nil, noParents); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		s.Run(t.Context())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return in off mode")
	}
	if err := s.Ready(); err != nil {
		t.Errorf("Ready = %v", err)
	}
}

// tokenRegistrar serves DomainService and records the token each push came with.
type tokenRegistrar struct {
	latchkeyv1connect.UnimplementedDomainServiceHandler
	mu     sync.Mutex
	tokens []string
}

func (r *tokenRegistrar) RegisterDomain(_ context.Context, req *connect.Request[latchkeyv1.RegisterDomainRequest]) (*connect.Response[latchkeyv1.RegisterDomainResponse], error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tokens = append(r.tokens, req.Header().Get("Authorization"))
	return connect.NewResponse(&latchkeyv1.RegisterDomainResponse{}), nil
}

// In remote mode the product is ready once Run's push is accepted, and every
// call to Latchkey carries the token file as it is now.
func TestServiceRemote(t *testing.T) {
	reg := &tokenRegistrar{}
	mux := http.NewServeMux()
	mux.Handle(latchkeyv1connect.NewDomainServiceHandler(reg))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	path := tokenFile(t, "first")

	s, err := ServiceFromEnv(enforceRegistration(t), env(map[string]string{
		"LATCHKEY_MODE": "remote", "LATCHKEY_ADDR": srv.URL, "LATCHKEY_TOKEN_FILE": path,
	}), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Ready(); err == nil {
		t.Error("ready before the push")
	}
	if _, err := s.Interceptor(testCaller, noParents); err != nil {
		t.Fatal(err)
	}
	s.Run(t.Context())
	if err := s.Ready(); err != nil {
		t.Errorf("Ready after the push = %v", err)
	}
	if err := os.WriteFile(path, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Run(t.Context())
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if want := "Bearer first,Bearer second"; strings.Join(reg.tokens, ",") != want {
		t.Errorf("tokens = %v, want %s", reg.tokens, want)
	}
}

// A redirect is not followed, so the token never leaves for another host.
func TestServiceRefusesRedirects(t *testing.T) {
	var asked, leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		leaked.Store(true)
	}))
	t.Cleanup(other.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(true)
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(srv.Close)

	s, err := ServiceFromEnv(enforceRegistration(t), env(map[string]string{
		"LATCHKEY_MODE": "remote", "LATCHKEY_ADDR": srv.URL, "LATCHKEY_TOKEN_FILE": tokenFile(t, "secret"),
	}), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tenants().EnsureTenant(t.Context(), connect.NewRequest(&latchkeyv1.EnsureTenantRequest{})); err == nil {
		t.Error("EnsureTenant followed a redirect")
	}
	if !asked.Load() {
		t.Error("LATCHKEY_ADDR was not called")
	}
	if leaked.Load() {
		t.Error("the redirect target was called")
	}
}

// Shadow mode never holds traffic back, so it is ready before any push.
func TestServiceShadowIsReady(t *testing.T) {
	s, err := ServiceFromEnv(enforceRegistration(t), env(map[string]string{
		"LATCHKEY_MODE": "shadow", "LATCHKEY_ADDR": "http://latchkey", "LATCHKEY_TOKEN_FILE": tokenFile(t, "t"),
	}), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Ready(); err != nil {
		t.Errorf("Ready = %v", err)
	}
}

// A token file removed after startup fails the call instead of sending it
// without a token.
func TestBearerFileMissing(t *testing.T) {
	var sent bool
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sent = true }))
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: bearerFile{path: filepath.Join(t.TempDir(), "none"), next: http.DefaultTransport}}
	resp, err := client.Get(srv.URL)
	if err == nil {
		_ = resp.Body.Close()
		t.Error("sent without a token")
	}
	if sent {
		t.Error("the server saw the request")
	}
}
