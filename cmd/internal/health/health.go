// Package health serves the Kubernetes probe endpoints. Latchkey answers from
// its in-memory snapshot, so readiness depends on the process alone and not on
// the database: a database outage is handled by the revision rule, not by
// pulling every replica out of service at once.
package health

import (
	"net/http"
	"sync/atomic"
)

// State tracks whether the process has started and whether it is stopping.
type State struct {
	started  atomic.Bool
	stopping atomic.Bool
}

// Mount registers the Kubernetes probe endpoints on mux.
func (s *State) Mount(mux *http.ServeMux) {
	mux.HandleFunc("/livez", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/startupz", s.probe(func() bool { return s.started.Load() }))
	mux.HandleFunc("/readyz", s.probe(func() bool { return s.started.Load() && !s.stopping.Load() }))
}

// MarkStarted reports the process started and ready. Call it once the
// listener is open and the snapshot is loaded.
func (s *State) MarkStarted() { s.started.Store(true) }

// MarkStopping fails readiness, so the load balancer stops sending new
// requests before the server shuts down.
func (s *State) MarkStopping() { s.stopping.Store(true) }

func (s *State) probe(ok func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if !ok() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}
