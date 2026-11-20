package latchkey

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// registrar is a fake DomainRegistrar. It fails the first failures calls,
// then succeeds, and records when each call came.
type registrar struct {
	mu       sync.Mutex
	failures int
	calls    []time.Time
	got      []*latchkeyv1.RegisterDomainRequest
	block    bool   // wait for the context instead of answering
	mutate   bool   // change the request it was handed, as a careless registrar might
	onCall   func() // runs at the start of each call
}

var errDown = connect.NewError(connect.CodeUnavailable, errors.New("latchkey is down"))

func (f *registrar) RegisterDomain(ctx context.Context, req *connect.Request[latchkeyv1.RegisterDomainRequest]) (*connect.Response[latchkeyv1.RegisterDomainResponse], error) {
	f.mu.Lock()
	f.calls = append(f.calls, time.Now())
	n := len(f.calls)
	f.got = append(f.got, req.Msg)
	block, mutate, onCall := f.block, f.mutate, f.onCall
	f.mu.Unlock()
	if onCall != nil {
		onCall()
	}
	if mutate {
		req.Msg.Kinds = nil
		req.Msg.Domain = "changed"
	}
	if block {
		// As a Connect client reports a deadline or a cancel.
		<-ctx.Done()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, connect.NewError(connect.CodeDeadlineExceeded, ctx.Err())
		}
		return nil, connect.NewError(connect.CodeCanceled, ctx.Err())
	}
	if n <= f.failures {
		return nil, errDown
	}
	return connect.NewResponse(&latchkeyv1.RegisterDomainResponse{Changed: true}), nil
}

// waitForCalls waits until f has had n calls. It fails the test if
// PushUntilDone, signalling done, returns first, or after five seconds.
func (f *registrar) waitForCalls(t *testing.T, n int, done <-chan struct{}) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for f.count() < n {
		select {
		case <-done:
			t.Fatalf("PushUntilDone returned after %d calls, want at least %d", f.count(), n)
		case <-deadline:
			t.Fatalf("%d calls after 5s, want %d", f.count(), n)
		case <-time.After(time.Millisecond):
		}
	}
}

func (f *registrar) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func newTestRegistration(t *testing.T) *Registration {
	t.Helper()
	r, err := NewRegistration("filament", "1.0.0", services(t, ingestion()...))
	if err != nil {
		t.Fatal(err)
	}
	r.firstWait, r.longestWait = 5*time.Millisecond, 20*time.Millisecond
	r.log = slog.New(slog.DiscardHandler)
	return r
}

// With no logger of its own, a Registration logs to slog's default as it is
// at each message, so a product that sets its default while the push is
// retrying still sees the later failures.
func TestPushLogsToTheCurrentDefault(t *testing.T) {
	r := newTestRegistration(t)
	r.log = nil
	// slog.SetDefault also redirects the log package, so restore both.
	old, w, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(old)
		log.SetOutput(w)
		log.SetFlags(flags)
	})
	var mu sync.Mutex
	var before, after bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(lockedWriter{&mu, &before}, nil)))
	f := &registrar{failures: 1, onCall: func() {
		slog.SetDefault(slog.New(slog.NewTextHandler(lockedWriter{&mu, &after}, nil)))
	}}
	r.PushUntilDone(t.Context(), f)
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(after.String(), "registering the domain failed") || before.Len() != 0 {
		t.Errorf("the failure went to the earlier default (%q), not the current one (%q)", before.String(), after.String())
	}
}

// lockedWriter serializes writes to w.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestPush(t *testing.T) {
	r := newTestRegistration(t)
	f := &registrar{}
	if err := r.Push(t.Context(), f); err != nil {
		t.Fatal(err)
	}
	if !r.Ready() {
		t.Error("not ready after a push")
	}
	if got := f.got[0]; got.GetDomain() != "filament" || got.GetVersion() != "1.0.0" || len(got.GetKinds()) != 3 {
		t.Errorf("pushed %v", got)
	}
}

func TestPushFailureLeavesItUnready(t *testing.T) {
	r := newTestRegistration(t)
	err := r.Push(t.Context(), &registrar{failures: 1})
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("err = %v", err)
	}
	if r.Ready() {
		t.Error("ready after a failed push")
	}
}

// A registrar that changes the request it is handed must not change what
// later pushes send, or race with them.
func TestPushSendsAFreshRequest(t *testing.T) {
	r := newTestRegistration(t)
	f := &registrar{mutate: true}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := r.Push(t.Context(), f); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	next := &registrar{}
	if err := r.Push(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	if got := next.got[0]; got.GetDomain() != "filament" || len(got.GetKinds()) != 3 {
		t.Errorf("the next push sent %v", got)
	}
}

// PushUntilDone retries with doubling waits up to the cap, and returns once
// a push succeeds, so its goroutine does not outlive the push.
func TestPushUntilDoneRetries(t *testing.T) {
	r := newTestRegistration(t)
	r.firstWait, r.longestWait = time.Second, 30*time.Second
	var waits []time.Duration
	r.sleep = func(_ context.Context, d time.Duration) bool {
		waits = append(waits, d)
		return true
	}
	f := &registrar{failures: 7}
	r.PushUntilDone(t.Context(), f)
	if !r.Ready() {
		t.Error("not ready")
	}
	if n := f.count(); n != 8 {
		t.Errorf("%d calls, want 8", n)
	}
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30}
	for i := range want {
		want[i] *= time.Second
	}
	if !slices.Equal(waits, want) {
		t.Errorf("waited %v, want %v", waits, want)
	}
}

// The real sleep waits, and gives up when the context ends.
func TestSleep(t *testing.T) {
	start := time.Now()
	if !sleep(t.Context(), 5*time.Millisecond) || time.Since(start) < 5*time.Millisecond {
		t.Error("sleep returned early")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if sleep(ctx, time.Hour) {
		t.Error("sleep outlived its context")
	}
}

// A push that never succeeds keeps the product running, unready, until its
// context ends, and then the goroutine stops.
func TestPushUntilDoneStopsWithItsContext(t *testing.T) {
	r := newTestRegistration(t)
	f := &registrar{failures: 1 << 30}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		r.PushUntilDone(ctx, f)
		close(done)
	}()
	f.waitForCalls(t, 3, done)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("PushUntilDone kept running after its context ended")
	}
	if r.Ready() {
		t.Error("ready without a successful push")
	}
}

// Cancelling during a push in flight stops it without another wait.
func TestPushUntilDoneStopsDuringAPush(t *testing.T) {
	r := newTestRegistration(t)
	var waits int
	r.sleep = func(ctx context.Context, d time.Duration) bool {
		waits++
		return sleep(ctx, d)
	}
	f := &registrar{block: true}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		r.PushUntilDone(ctx, f)
		close(done)
	}()
	f.waitForCalls(t, 1, done)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("PushUntilDone kept running after its context ended")
	}
	if n := f.count(); n != 1 {
		t.Errorf("%d calls after cancelling, want 1", n)
	}
	if waits != 0 {
		t.Errorf("waited %d times after the push was cancelled", waits)
	}
}

func TestPushUntilDoneWithAnEndedContext(t *testing.T) {
	r := newTestRegistration(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := &registrar{}
	r.PushUntilDone(ctx, f) // returns at once
	if r.Ready() {
		t.Error("ready")
	}
	if n := f.count(); n != 0 {
		t.Errorf("pushed %d times with an ended context", n)
	}
}

// A nil registrar is a wiring mistake. It fails the push, and PushUntilDone
// logs it and returns rather than panicking or retrying forever.
func TestPushWithoutARegistrar(t *testing.T) {
	r := newTestRegistration(t)
	if err := r.Push(t.Context(), nil); !errors.Is(err, errNoRegistrar) {
		t.Errorf("Push(nil) = %v", err)
	}
	r.PushUntilDone(t.Context(), nil)
	if r.Ready() {
		t.Error("ready")
	}
}

// levels records the level of every log record.
type levels struct {
	mu  sync.Mutex
	got []slog.Level
}

func (l *levels) Enabled(context.Context, slog.Level) bool { return true }
func (l *levels) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *levels) WithGroup(string) slog.Handler            { return l }
func (l *levels) Handle(_ context.Context, rec slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, rec.Level)
	return nil
}

// A failure only someone can fix is logged as an error, a passing one as a
// warning. Both are retried.
func TestPushUntilDoneLogLevels(t *testing.T) {
	for _, tc := range []struct {
		code connect.Code
		want slog.Level
	}{
		{connect.CodeUnavailable, slog.LevelWarn},
		{connect.CodeDeadlineExceeded, slog.LevelWarn},
		{connect.CodeInvalidArgument, slog.LevelError},
		{connect.CodeNotFound, slog.LevelError},
		{connect.CodePermissionDenied, slog.LevelError},
		{connect.CodeUnauthenticated, slog.LevelError},
		{connect.CodeFailedPrecondition, slog.LevelError},
		{connect.CodeUnimplemented, slog.LevelError},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			r := newTestRegistration(t)
			h := &levels{}
			r.log = slog.New(h)
			r.sleep = func(context.Context, time.Duration) bool { return true }
			f := &codeRegistrar{code: tc.code, failures: 2}
			r.PushUntilDone(t.Context(), f)
			if !slices.Equal(h.got, []slog.Level{tc.want, tc.want}) || !r.Ready() {
				t.Errorf("logged %v, ready %v", h.got, r.Ready())
			}
		})
	}
}

// codeRegistrar fails its first failures calls with code.
type codeRegistrar struct {
	code     connect.Code
	failures int
}

func (f *codeRegistrar) RegisterDomain(context.Context, *connect.Request[latchkeyv1.RegisterDomainRequest]) (*connect.Response[latchkeyv1.RegisterDomainResponse], error) {
	if f.failures > 0 {
		f.failures--
		return nil, connect.NewError(f.code, errors.New("no"))
	}
	return connect.NewResponse(&latchkeyv1.RegisterDomainResponse{}), nil
}

// A registrar that panics, here a nil pointer that is not a nil interface,
// fails the push instead of ending the product, and is logged as an error.
func TestPushWithAPanickingRegistrar(t *testing.T) {
	r := newTestRegistration(t)
	var d *registrar // typed nil
	err := r.Push(t.Context(), d)
	if !errors.Is(err, errRegistrarPanicked) || !needsAFix(err) {
		t.Fatalf("Push(typed nil) = %v", err)
	}
	if r.Ready() {
		t.Error("ready")
	}
	h := &levels{}
	r.log = slog.New(h)
	ctx, cancel := context.WithCancel(t.Context())
	r.sleep = func(context.Context, time.Duration) bool { cancel(); return false }
	r.PushUntilDone(ctx, d)
	if !slices.Equal(h.got, []slog.Level{slog.LevelError}) {
		t.Errorf("logged %v", h.got)
	}
}

// A server that takes the call and never answers costs one attempt. The
// attempt's deadline runs out, which is logged as a warning and retried.
func TestPushUntilDoneBoundsEachAttempt(t *testing.T) {
	r := newTestRegistration(t)
	r.attemptTimeout = 5 * time.Millisecond
	h := &levels{}
	r.log = slog.New(h)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &registrar{block: true}
	r.sleep = func(context.Context, time.Duration) bool {
		if f.count() == 3 {
			cancel()
			return false
		}
		return true
	}
	done := make(chan struct{})
	go func() {
		r.PushUntilDone(ctx, f)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a hung attempt stopped the loop")
	}
	if n := f.count(); n != 3 {
		t.Errorf("%d attempts, want 3", n)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !slices.Equal(h.got, []slog.Level{slog.LevelWarn, slog.LevelWarn, slog.LevelWarn}) {
		t.Errorf("logged %v", h.got)
	}
}

// An attempt's deadline is shorter than the longest wait between attempts,
// so a hung server costs less than one backoff step.
func TestPushAttemptTimeoutIsUnderTheBackoffCap(t *testing.T) {
	if pushAttemptTimeout <= 0 || pushAttemptTimeout >= longestPushWait {
		t.Errorf("pushAttemptTimeout %v, want between 0 and longestPushWait %v", pushAttemptTimeout, longestPushWait)
	}
}
