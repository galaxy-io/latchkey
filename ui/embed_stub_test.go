//go:build !embedui

package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Without the build, every page is the placeholder, under the base policy.
func TestStubHandler(t *testing.T) {
	h, err := Handler(Config{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/members", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "not embedded") {
		t.Errorf("GET = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != basePolicy {
		t.Errorf("policy = %q, want %q", got, basePolicy)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/latchkey.v1.Unknown/Call", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST = %d, want 404", rec.Code)
	}
}
