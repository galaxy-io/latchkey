package health

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbes(t *testing.T) {
	var s State
	mux := http.NewServeMux()
	s.Mount(mux)
	probe := func(path string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}
	for _, step := range []struct {
		name                 string
		mark                 func()
		live, startup, ready int
	}{
		{"booting", func() {}, 200, 503, 503},
		{"started", s.MarkStarted, 200, 200, 200},
		{"stopping", s.MarkStopping, 200, 200, 503},
	} {
		step.mark()
		if got := probe("/livez"); got != step.live {
			t.Errorf("%s: /livez = %d, want %d", step.name, got, step.live)
		}
		if got := probe("/startupz"); got != step.startup {
			t.Errorf("%s: /startupz = %d, want %d", step.name, got, step.startup)
		}
		if got := probe("/readyz"); got != step.ready {
			t.Errorf("%s: /readyz = %d, want %d", step.name, got, step.ready)
		}
	}
}
