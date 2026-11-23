package ui

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSPAHandler(t *testing.T) {
	build := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><head><script>boot()</script><style>a{}</style></head>app")},
		"favicon.svg":          {Data: []byte("<svg/>")},
		"assets/index-abc.js":  {Data: []byte("console.log(1)")},
		"assets/index-abc.css": {Data: []byte("body{}")},
	}
	handler, err := spaHandler(build, Config{ProductURLs: map[string]string{"filament": "https://filament.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	index := `<!doctype html><head><script>boot()</script><style>a{}</style>` +
		`<script type="application/json" id="latchkey-runtime-config">{"products":{"filament":"https://filament.example.com"}}</script></head>app`

	tests := []struct {
		name         string
		method       string
		path         string
		status       int
		body         string
		cacheControl string
	}{
		{name: "root serves index.html", path: "/", status: http.StatusOK, body: index, cacheControl: "no-cache"},
		{name: "existing file is served", path: "/favicon.svg", status: http.StatusOK, body: "<svg/>"},
		{name: "asset is cached forever", path: "/assets/index-abc.js", status: http.StatusOK, body: "console.log(1)", cacheControl: "public, max-age=31536000, immutable"},
		{name: "client route falls back to index.html", path: "/bindings/b-1", status: http.StatusOK, body: index, cacheControl: "no-cache"},
		{name: "index.html is rendered", path: "/index.html", status: http.StatusOK, body: index, cacheControl: "no-cache"},
		{name: "missing asset is a 404", path: "/assets/index-old.js", status: http.StatusNotFound},
		{name: "assets directory falls back to index.html", path: "/assets", status: http.StatusOK, body: index, cacheControl: "no-cache"},
		{name: "an unserved RPC is a 404", method: http.MethodPost, path: "/latchkey.v1.RoleService/ListRoles", status: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(cmp.Or(tt.method, http.MethodGet), tt.path, nil))

			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if tt.body != "" && rec.Body.String() != tt.body {
				t.Errorf("body = %q, want %q", rec.Body.String(), tt.body)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.cacheControl {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cacheControl)
			}
		})
	}
}

// The policy allows exactly the inline script and style index.html carries,
// and the style Radix ScrollArea renders, by hash, and never 'unsafe-inline'
// for either.
func TestSPAHandlerPolicy(t *testing.T) {
	build := fstest.MapFS{"index.html": {Data: []byte("<head><script>boot()</script><style>a{}</style></head>")}}
	handler, err := spaHandler(build, Config{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	policy := rec.Header().Get("Content-Security-Policy")
	directives := map[string]string{}
	for directive := range strings.SplitSeq(policy, "; ") {
		name, value, _ := strings.Cut(directive, " ")
		directives[name] = value
	}
	for name, want := range map[string]string{
		"default-src":     "'none'",
		"script-src":      "'self' " + hash("boot()"),
		"style-src":       "'self' " + hash("a{}") + " 'sha256-vGQdhYJbTuF+M8iCn1IZCHpdkiICocWHDq4qnQF4Rjw='",
		"connect-src":     "'self'",
		"img-src":         "'self' data: https:",
		"frame-ancestors": "'none'",
	} {
		if directives[name] != want {
			t.Errorf("%s = %q, want %q", name, directives[name], want)
		}
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q", got)
	}
}

// Signing in calls the identity provider, so the policy lets the page reach
// its origin, and only its origin.
func TestSPAHandlerPolicyAllowsIssuer(t *testing.T) {
	build := fstest.MapFS{"index.html": {Data: []byte("<head></head>")}}
	handler, err := spaHandler(build, Config{OIDC: &OIDC{Issuer: "https://idp.example.com/realms/acme", ClientID: "ui", TenantClaim: "org"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if policy := rec.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "connect-src 'self' https://idp.example.com;") {
		t.Errorf("policy = %q, want connect-src to allow the issuer's origin", policy)
	}
}

// A provider may exchange tokens on another host, as Google does, so the
// policy allows the origins of the endpoints discovery named, each once.
func TestSPAHandlerPolicyAllowsDiscoveredEndpoints(t *testing.T) {
	build := fstest.MapFS{"index.html": {Data: []byte("<head></head>")}}
	handler, err := spaHandler(build, Config{OIDC: &OIDC{
		Issuer: "https://accounts.google.com", ClientID: "ui", TenantClaim: "hd",
		Endpoints: []string{
			"https://oauth2.googleapis.com/token", "https://openidconnect.googleapis.com/v1/userinfo",
			"https://oauth2.googleapis.com/revoke",
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	want := "connect-src 'self' https://accounts.google.com https://oauth2.googleapis.com https://openidconnect.googleapis.com;"
	if policy := rec.Header().Get("Content-Security-Policy"); !strings.Contains(policy, want) {
		t.Errorf("policy = %q\nwant it to contain %q", policy, want)
	}
	if strings.Contains(rec.Body.String(), "googleapis") {
		t.Error("the endpoints were written into the page")
	}
}

func TestSPAHandlerNeedsHead(t *testing.T) {
	if _, err := spaHandler(fstest.MapFS{"index.html": {Data: []byte("app")}}, Config{}); err == nil {
		t.Error("spaHandler accepted an index.html without </head>")
	}
	if _, err := spaHandler(fstest.MapFS{}, Config{}); err == nil {
		t.Error("spaHandler accepted a build without index.html")
	}
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}
