package server

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/galaxy-io/latchkey/engine"
)

// countingStore counts saves, failing while fail is set. Like a real
// store, it reports a user as saved only the first time.
type countingStore struct {
	Store
	mu    sync.Mutex
	saves map[jitUser]int
	fail  bool
}

func (c *countingStore) SaveJITSubject(_ context.Context, tenant string, s engine.Subject) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return false, errors.New("database down")
	}
	c.saves[jitUser{tenant, s}]++
	return c.saves[jitUser{tenant, s}] == 1, nil
}

func (c *countingStore) count(u jitUser) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saves[u]
}

func (c *countingStore) setFail(fail bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fail = fail
}

// savedCounter is a counter that keeps its total.
type savedCounter struct {
	noop.Int64Counter
	n atomic.Int64
}

func (c *savedCounter) Add(_ context.Context, n int64, _ ...metric.AddOption) { c.n.Add(n) }

// drain saves everything queued so far.
func drain(j *jitSaver) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); j.run(ctx) }()
	for len(j.queue) > 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond) // the last save in flight
	cancel()
	<-done
}

// A saver starts no goroutine of its own: only run does work, and it stops
// with its context.
func TestJITSaverStartsNothing(t *testing.T) {
	before := runtime.NumGoroutine()
	for range 50 {
		newJITSaver(&countingStore{saves: map[jitUser]int{}}, 10, time.Hour)
	}
	if after := runtime.NumGoroutine(); after > before+5 {
		t.Errorf("goroutines went from %d to %d making 50 savers", before, after)
	}
}

func TestJITSaver(t *testing.T) {
	carol := jitUser{"acme", engine.Subject{Type: engine.User, ID: "carol"}}
	dave := jitUser{"acme", engine.Subject{Type: engine.User, ID: "dave"}}

	t.Run("saves a user once while remembered", func(t *testing.T) {
		store := &countingStore{saves: map[jitUser]int{}}
		j := newJITSaver(store, 10, time.Hour)
		for range 5 {
			j.add(carol)
		}
		drain(j)
		if n := store.count(carol); n != 1 {
			t.Errorf("saved %d times, want once", n)
		}
	})

	t.Run("saves again once forgotten", func(t *testing.T) {
		store := &countingStore{saves: map[jitUser]int{}}
		j := newJITSaver(store, 10, 20*time.Millisecond)
		saved := &savedCounter{}
		j.saved = saved
		j.add(carol)
		drain(j)
		time.Sleep(50 * time.Millisecond)
		j.add(carol)
		drain(j)
		if n := store.count(carol); n != 2 {
			t.Errorf("saved %d times, want twice", n)
		}
		if n := saved.n.Load(); n != 1 {
			t.Errorf("counted %d users saved, want one: the second save found her there", n)
		}
	})

	t.Run("remembers at most its size", func(t *testing.T) {
		store := &countingStore{saves: map[jitUser]int{}}
		j := newJITSaver(store, 1, time.Hour)
		j.add(carol)
		j.add(dave) // carol is forgotten to make room
		j.add(carol)
		drain(j)
		if j.seen.Len() != 1 || store.count(carol) != 2 {
			t.Errorf("remembered %d, saved carol %d times; want 1 and 2", j.seen.Len(), store.count(carol))
		}
	})

	t.Run("a failed save is tried again", func(t *testing.T) {
		store := &countingStore{saves: map[jitUser]int{}, fail: true}
		j := newJITSaver(store, 10, time.Hour)
		saved := &savedCounter{}
		j.saved = saved
		j.add(carol)
		drain(j)
		if n := saved.n.Load(); n != 0 {
			t.Errorf("counted %d saves while every save failed, want none", n)
		}
		store.setFail(false)
		j.add(carol)
		drain(j)
		if n := store.count(carol); n != 1 {
			t.Errorf("saved %d times after the database came back, want once", n)
		}
		if n := saved.n.Load(); n != 1 {
			t.Errorf("counted %d saves, want the one that succeeded", n)
		}
	})
}
