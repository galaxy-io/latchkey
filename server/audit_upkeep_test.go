package server

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore/sqlite"
)

// maintained is a store whose audit log needs upkeep. With hangFirst its
// first run never finishes on its own.
type maintained struct {
	Store
	calls     atomic.Int64
	hangFirst bool
}

func (m *maintained) MaintainAudit(ctx context.Context) error {
	if m.calls.Add(1) == 1 && m.hangFirst {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

// upkeep starts a server over a store that needs audit upkeep, changed by
// configure before Run starts, and returns the store and what stops Run
// and waits for it.
func upkeep(t *testing.T, hangFirst bool, configure func(*Server)) (*maintained, func()) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	m := &maintained{Store: store, hangFirst: hangFirst}
	s, err := New(t.Context(), m, noCallers{}, Authority{})
	if err != nil {
		t.Fatal(err)
	}
	configure(s)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	return m, func() { stop(); <-done }
}

// waitForRuns waits until upkeep has run at least n times.
func waitForRuns(t *testing.T, m *maintained, n int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for m.calls.Load() < n {
		if time.Now().After(deadline) {
			t.Fatalf("upkeep ran %d times, want %d", m.calls.Load(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Run maintains the audit log at start, before the first interval passes,
// for a store that needs it.
func TestRunMaintainsTheAuditLogAtStart(t *testing.T) {
	m, stop := upkeep(t, false, func(*Server) {})
	t.Cleanup(stop)
	waitForRuns(t, m, 1)
	time.Sleep(50 * time.Millisecond)
	if n := m.calls.Load(); n != 1 {
		t.Fatalf("upkeep ran %d times with a day between runs, want once", n)
	}
}

// It runs again every interval. A run that hangs is cut off at
// refreshTimeout and the next ones still happen. Upkeep ends with Run.
func TestRunKeepsMaintainingTheAuditLog(t *testing.T) {
	m, stop := upkeep(t, true, func(s *Server) {
		s.auditInterval = 10 * time.Millisecond
		s.refreshTimeout = 20 * time.Millisecond
	})
	waitForRuns(t, m, 3)
	stop()
	calls := m.calls.Load()
	time.Sleep(50 * time.Millisecond)
	if after := m.calls.Load(); after != calls {
		t.Fatalf("upkeep ran %d more times after Run returned", after-calls)
	}
}
