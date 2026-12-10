package latchkey

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// A single check is cached for the TTL. A request with several checks
// skips the cache, so they all come from one snapshot.
func TestInterceptorCachesDecisions(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1", "filament.pipeline/update/p2")
	az.denied = "bob"
	h := serve(t, ModeRemote, az)
	now := time.Now()
	h.ic.cache.now = func() time.Time { return now }

	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	err := h.call(pUpdate, "bob", id("p1")) // another subject
	wantCode(t, err, connect.CodePermissionDenied)
	first := h.call(pUpdate, "bob", id("p1"))
	wantCode(t, first, connect.CodePermissionDenied) // denies are cached too, with their reason
	if first.Error() != err.Error() {
		t.Errorf("a cached deny reads %q, the first %q", first, err)
	}
	if n := len(az.calls()); n != 2 {
		t.Fatalf("%d calls, want 2: one per subject", n)
	}

	wantCode(t, h.callMany("alice", "p1", "p2"), 0)
	wantCode(t, h.callMany("alice", "p1", "p2"), 0)
	if n := len(az.calls()); n != 4 {
		t.Fatalf("%d calls, want 4: a batch is never cached", n)
	}

	now = now.Add(DefaultDecisionCacheTTL)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	if n := len(az.calls()); n != 5 {
		t.Fatalf("%d calls, want 5: the decision expired", n)
	}

	// A response at a newer revision makes the tenant's older decisions stale.
	az.set(func(a *fakeAuthorizer) { a.revision = 7 })
	wantCode(t, h.call(pUpdate, "alice", id("p2")), 0)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	if n := len(az.calls()); n != 7 {
		t.Fatalf("%d calls, want 7: p1 was asked again once, at the new revision", n)
	}

	// So does a newer instance revision, for every tenant.
	az.set(func(a *fakeAuthorizer) { a.instance = 3 })
	wantCode(t, h.call(pUpdate, "alice", id("p3")), connect.CodePermissionDenied)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	if n := len(az.calls()); n != 9 {
		t.Fatalf("%d calls, want 9: p1 was asked again at the new instance revision", n)
	}
}

// A missing tenant's deny is not cached, so the first check after the
// tenant is provisioned asks again.
func TestInterceptorDoesNotCacheAMissingTenant(t *testing.T) {
	az := newAuthorizer()
	az.reason = latchkeyv1.DenyReason_DENY_REASON_TENANT_NOT_PROVISIONED
	h := serve(t, ModeRemote, az)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), connect.CodePermissionDenied)
	az.set(func(a *fakeAuthorizer) { a.allowed["filament.pipeline/update/p1"] = true })
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	if n := len(az.calls()); n != 2 {
		t.Fatalf("%d calls, want 2: the missing tenant's deny was not cached", n)
	}
}

// Embedded mode caches no decision, whatever the TTL: the snapshot is the
// cache.
func TestInterceptorEmbeddedHasNoCache(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1")
	h := serve(t, ModeEmbedded, az, WithDecisionCacheTTL(MaxDecisionCacheTTL))
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	if n := len(az.calls()); n != 2 {
		t.Fatalf("%d calls, want 2", n)
	}
}

func TestInterceptorCacheOff(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1")
	h := serve(t, ModeRemote, az, WithDecisionCacheTTL(0))
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	if n := len(az.calls()); n != 2 {
		t.Fatalf("%d calls, want 2", n)
	}
}

// The cache holds at most maxCachedDecisions decisions and as many tenants'
// revisions.
func TestDecisionCacheLimits(t *testing.T) {
	now := time.Now()
	c := newDecisionCache(time.Second, func() time.Time { return now })
	alice := &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "alice"}
	fill := func(prefix string) {
		for i := range maxCachedDecisions {
			c.put("acme", alice, check{kind: "filament.pipeline", action: update, id: fmt.Sprint(prefix, i)}, true, latchkeyv1.DenyReason_DENY_REASON_UNSPECIFIED, 0, 0)
		}
	}
	fill("a")
	if n := c.len(); n != maxCachedDecisions {
		t.Fatalf("len = %d", n)
	}
	// Full: one more clears them all.
	c.put("acme", alice, check{kind: "filament.pipeline", action: update, id: "extra"}, true, latchkeyv1.DenyReason_DENY_REASON_UNSPECIFIED, 0, 0)
	if n := c.len(); n != 1 {
		t.Fatalf("len = %d after a put into a full cache, want 1", n)
	}
	// A decision is the tenant's and the subject's own.
	if _, ok := c.get("other", alice, check{kind: "filament.pipeline", action: update, id: "extra"}); ok {
		t.Error("another tenant hit acme's decision")
	}
	bob := &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "bob"}
	if _, ok := c.get("acme", bob, check{kind: "filament.pipeline", action: update, id: "extra"}); ok {
		t.Error("bob hit alice's decision")
	}
	// Tenants: past the limit, revisions and decisions are dropped together,
	// so no stale decision looks fresh.
	for i := range maxCachedDecisions {
		c.seen(fmt.Sprint("t", i), 1, 0)
	}
	c.seen("one-more", 1, 0)
	if n := len(c.revisions); n != 1 || c.len() != 0 {
		t.Errorf("%d revisions and %d decisions, want 1 and 0", n, c.len())
	}
}

// fakePurger records purges and fails as told.
type fakePurger struct {
	mu     sync.Mutex
	tried  []string // every attempt's resource id, in order
	got    []string
	fails  int   // transient failures before succeeding
	err    error // a lasting error
	panics bool
	calls  int
}

func (p *fakePurger) PurgeResource(_ context.Context, req *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.tried = append(p.tried, req.Msg.GetResourceId())
	if p.panics {
		panic("purger bug")
	}
	if p.err != nil {
		return nil, p.err
	}
	if p.fails > 0 {
		p.fails--
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("down"))
	}
	p.got = append(p.got, req.Msg.GetTenant()+"/"+req.Msg.GetKind()+"/"+req.Msg.GetResourceId())
	return connect.NewResponse(&latchkeyv1.PurgeResourceResponse{}), nil
}

func (p *fakePurger) state() ([]string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.got...), p.calls
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// A successful delete of a resource-scoped kind is purged. A failed delete,
// another action, and a kind with no resource bindings are not.
func TestInterceptorPurgesDeletes(t *testing.T) {
	p := &fakePurger{fails: 2}
	az := newAuthorizer("filament.pipeline/delete/p1", "filament.setting/delete/s1", "filament.pipeline/update/p1", "filament.pipeline/delete/p2")
	h := serve(t, ModeRemote, az, WithPurger(p))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.ic.Run(ctx) }()

	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0)
	h.mu.Lock()
	h.fail = true
	h.mu.Unlock()
	wantCode(t, h.call(pDelete, "alice", &latchkeyv1.CheckRequest{ResourceId: "p2", Kind: "s1"}), connect.CodeInternal)
	h.mu.Lock()
	h.fail = false
	h.mu.Unlock()
	wantCode(t, h.call(pDelete, "alice", &latchkeyv1.CheckRequest{ResourceId: "p1", Kind: "s1"}), 0)

	waitFor(t, "the purge", func() bool { got, _ := p.state(); return len(got) == 1 })
	cancel()
	<-done
	got, calls := p.state()
	if got[0] != "acme/filament.pipeline/p1" || calls != 3 {
		t.Errorf("purges = %v after %d calls, want only acme/filament.pipeline/p1 after 2 retries", got, calls)
	}
}

// A purge the server refuses for good, or a panicking Purger, is dropped
// after one try, one that keeps failing after maxPurgeAttempts, and the
// queue moves on.
func TestRunDropsPurgesThatCannotSucceed(t *testing.T) {
	retries := func(id string) []string {
		out := make([]string, maxPurgeAttempts)
		for i := range out {
			out[i] = id
		}
		return out
	}
	for name, tc := range map[string]struct {
		p     *fakePurger
		tried []string
	}{
		"refused":       {&fakePurger{err: connect.NewError(connect.CodePermissionDenied, errors.New("not the owner"))}, []string{"a", "b"}},
		"panics":        {&fakePurger{panics: true}, []string{"a", "b"}},
		"keeps failing": {&fakePurger{fails: 1 << 30}, append(retries("a"), retries("b")...)},
	} {
		p := tc.p
		t.Run(name, func(t *testing.T) {
			h := serve(t, ModeRemote, newAuthorizer(), WithPurger(p))
			h.ic.queuePurges(t.Context(), "acme", []check{{kind: "filament.pipeline", action: del, id: "a"}, {kind: "filament.pipeline", action: del, id: "b"}})
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() { defer close(done); h.ic.Run(ctx) }()
			waitFor(t, "both purges", func() bool { _, calls := p.state(); return calls == len(tc.tried) })
			cancel()
			<-done
			p.mu.Lock()
			tried := slices.Clone(p.tried)
			p.mu.Unlock()
			if !slices.Equal(tried, tc.tried) {
				t.Errorf("attempts = %v, want %v", tried, tc.tried)
			}
			if !strings.Contains(h.logged(), "dropping it") {
				t.Errorf("no error logged:\n%s", h.logged())
			}
		})
	}
}

// Shadow mode purges too: the handler deleted the resource whether or not
// the check allowed it.
func TestInterceptorShadowPurges(t *testing.T) {
	p := &fakePurger{}
	h := serve(t, ModeShadow, newAuthorizer(), WithPurger(p))
	go h.ic.Run(t.Context())
	wantCode(t, h.call(pDelete, "alice", &latchkeyv1.CheckRequest{ResourceId: "p1", Kind: "s1"}), 0)
	waitFor(t, "the purge", func() bool { got, _ := p.state(); return len(got) == 1 })
}

// The queue holds maxQueuedPurges, drops more with a warning, and Run with
// no Purger returns at once.
func TestPurgeQueueLimit(t *testing.T) {
	h := serve(t, ModeRemote, newAuthorizer(), WithPurger(&fakePurger{}))
	deleted := make([]check, maxQueuedPurges+1)
	for i := range deleted {
		deleted[i] = check{kind: "filament.pipeline", action: del, id: fmt.Sprint(i)}
	}
	h.ic.queuePurges(t.Context(), "acme", deleted)
	if n := len(h.ic.purges); n != maxQueuedPurges {
		t.Errorf("queued %d, want %d", n, maxQueuedPurges)
	}
	if !strings.Contains(h.logged(), "purge queue full") {
		t.Error("the dropped purge was not logged")
	}

	none := serve(t, ModeRemote, newAuthorizer())
	none.ic.queuePurges(t.Context(), "acme", deleted[:1])
	ran := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { defer close(ran); none.ic.Run(ctx) }()
	select {
	case <-ran:
	case <-time.After(time.Second):
		t.Error("Run with no Purger did not return at once")
	}
}

// openTail opens a Tail stream as alice on p1 and reads its first message.
func openTail(t *testing.T, h *harness) *connect.ServerStreamForClient[latchkeyv1.CheckResponse] {
	t.Helper()
	c := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](h.srv.Client(), h.srv.URL+pTail)
	req := connect.NewRequest(id("p1"))
	req.Header().Set("X-User", "alice")
	// A stream left open by a bug ends with the test, not with go test's
	// timeout.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	s, err := c.CallServerStream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// A server stream is checked on its first message, before the handler sees
// it.
func TestInterceptorChecksServerStreams(t *testing.T) {
	h := serve(t, ModeRemote, newAuthorizer())
	s := openTail(t, h)
	if s.Receive() {
		t.Fatal("a denied stream sent a message")
	}
	wantCode(t, s.Err(), connect.CodePermissionDenied)
	if h.ran(pTail) {
		t.Error("the handler ran")
	}
}

// A client stream is checked before its handler starts.
func TestInterceptorChecksClientStreams(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		az := newAuthorizer()
		if allowed {
			az = newAuthorizer("filament.pipeline/create/")
		}
		h := serve(t, ModeRemote, az)
		c := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](h.srv.Client(), h.srv.URL+pUpload)
		s := c.CallClientStream(t.Context())
		s.RequestHeader().Set("X-User", "alice")
		_ = s.Send(id("x"))
		_, err := s.CloseAndReceive()
		if allowed {
			wantCode(t, err, 0)
		} else {
			wantCode(t, err, connect.CodePermissionDenied)
		}
		if h.ran(pUpload) != allowed {
			t.Errorf("allowed %v: the handler ran: %v", allowed, h.ran(pUpload))
		}
	}
}

// An open stream is rechecked: a deny closes it, one failed recheck does
// not, two in a row do. The recheck goroutine ends with the handler.
func TestInterceptorRechecksStreams(t *testing.T) {
	for _, tc := range []struct {
		name   string
		after  func(a *fakeAuthorizer)
		want   connect.Code
		denies int // a deny closes the stream at once
	}{
		{"revoked", func(a *fakeAuthorizer) { a.allowed = map[string]bool{} }, connect.CodePermissionDenied, 1},
		{"unreachable", func(a *fakeAuthorizer) { a.err = errors.New("down") }, connect.CodeUnavailable, 0},
		{"panicking", func(a *fakeAuthorizer) { a.panics = true }, connect.CodeUnavailable, 0},
	} {
		for _, mode := range []Mode{ModeRemote, ModeEmbedded} {
			t.Run(tc.name+"/"+mode.String(), func(t *testing.T) {
				az := newAuthorizer("filament.pipeline/update/p1")
				h := serve(t, mode, az, WithRecheckInterval(5*time.Millisecond))
				s := openTail(t, h)
				if !s.Receive() {
					t.Fatalf("the stream did not open: %v", s.Err())
				}
				waitFor(t, "a recheck", func() bool { return len(az.calls()) > 2 })
				az.set(tc.after)
				if s.Receive() {
					t.Fatal("the stream sent another message")
				}
				wantCode(t, s.Err(), tc.want)
				waitFor(t, "the recheck goroutine to end", func() bool { return h.ic.rechecks.Load() == 0 })
				az.mu.Lock()
				defer az.mu.Unlock()
				if az.denies != tc.denies {
					t.Errorf("%d denied rechecks, want %d", az.denies, tc.denies)
				}
			})
		}
	}
}

// A handler that ignores its context cannot keep sending once a recheck
// closed the stream.
func TestInterceptorClosesStreamsThatIgnoreTheirContext(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1")
	h := serve(t, ModeRemote, az, WithRecheckInterval(5*time.Millisecond))
	c := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](h.srv.Client(), h.srv.URL+pFlood)
	req := connect.NewRequest(id("p1"))
	req.Header().Set("X-User", "alice")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	s, err := c.CallServerStream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got := 0
	for s.Receive() {
		if got++; got == 5 {
			az.set(func(a *fakeAuthorizer) { a.allowed = map[string]bool{} })
		}
	}
	wantCode(t, s.Err(), connect.CodePermissionDenied)
	if got > 1000 {
		t.Errorf("%d messages, want the stream closed soon after the deny", got)
	}
}

// A bidirectional stream checks the tenant before its handler starts.
func TestInterceptorChecksBidiStreams(t *testing.T) {
	h := serve(t, ModeRemote, newAuthorizer())
	c := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](h.srv.Client(), h.srv.URL+pChat)
	s := c.CallBidiStream(t.Context())
	s.RequestHeader().Set("X-User", "alice")
	_ = s.Send(id("x"))
	_ = s.CloseRequest()
	if _, err := s.Receive(); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("err = %v, want permission_denied", err)
	}
	_ = s.CloseResponse()
	if h.ran(pChat) {
		t.Error("the handler ran")
	}
}

// A read waiting for the client's next message when a recheck closes the
// stream gets the deny, not the message.
func TestInterceptorClosesWaitingReads(t *testing.T) {
	az := newAuthorizer("filament.pipeline/create/")
	h := serve(t, ModeRemote, az, WithRecheckInterval(5*time.Millisecond))
	c := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](h.srv.Client(), h.srv.URL+pUpload)
	s := c.CallClientStream(t.Context())
	s.RequestHeader().Set("X-User", "alice")
	if err := s.Send(id("first")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first message", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.uploaded == 1 })
	az.set(func(a *fakeAuthorizer) { a.allowed = map[string]bool{} })
	waitFor(t, "the recheck to close the stream", func() bool { return h.ic.rechecks.Load() == 0 })
	_ = s.Send(id("second"))
	_, err := s.CloseAndReceive()
	wantCode(t, err, connect.CodePermissionDenied)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.uploaded != 1 {
		t.Errorf("the handler received %d messages, want only the one before the deny", h.uploaded)
	}
}

func TestInterceptorRecheckSurvivesOneFailure(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1")
	h := serve(t, ModeRemote, &flakyAuthorizer{fakeAuthorizer: az, failOn: 2}, WithRecheckInterval(5*time.Millisecond))
	s := openTail(t, h)
	if !s.Receive() {
		t.Fatalf("the stream did not open: %v", s.Err())
	}
	waitFor(t, "rechecks past the failure", func() bool { return len(az.calls()) > 4 })
	close(h.stream) // the handler ends normally
	if s.Receive() || s.Err() != nil {
		t.Errorf("the stream ended with %v, want a clean end", s.Err())
	}
	waitFor(t, "the recheck goroutine to end", func() bool { return h.ic.rechecks.Load() == 0 })
}

// flakyAuthorizer fails its failOn-th call only.
type flakyAuthorizer struct {
	*fakeAuthorizer
	mu     sync.Mutex
	n      int
	failOn int
}

func (f *flakyAuthorizer) CheckBatch(ctx context.Context, req *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error) {
	f.mu.Lock()
	f.n++
	fail := f.n == f.failOn
	f.mu.Unlock()
	resp, err := f.fakeAuthorizer.CheckBatch(ctx, req)
	if fail {
		return nil, errors.New("blip")
	}
	return resp, err
}

// Shadow streams are never closed by a recheck, since none runs.
func TestInterceptorShadowStreams(t *testing.T) {
	h := serve(t, ModeShadow, newAuthorizer(), WithRecheckInterval(5*time.Millisecond))
	s := openTail(t, h)
	if !s.Receive() {
		t.Fatalf("shadow mode closed the stream: %v", s.Err())
	}
	if n := h.ic.rechecks.Load(); n != 0 {
		t.Errorf("%d rechecks in shadow mode", n)
	}
}

func TestHTTP(t *testing.T) {
	for _, mode := range []Mode{ModeRemote, ModeEmbedded} {
		t.Run(mode.String(), func(t *testing.T) { testHTTPEnforces(t, mode) })
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	shadow := serve(t, ModeShadow, newAuthorizer())
	route, err := shadow.ic.HTTP(&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: read}, nil, ok)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	route.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusNoContent || !strings.Contains(shadow.logged(), "code=unauthenticated") {
		t.Errorf("shadow = %d, log:\n%s", w.Code, shadow.logged())
	}
}

func testHTTPEnforces(t *testing.T, mode Mode) {
	az := newAuthorizer("filament.pipeline/invoke/p1")
	h := serve(t, mode, az)
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	route, err := h.ic.HTTP(&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: invoke}, func(r *http.Request) string { return r.URL.Query().Get("id") }, ok)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("POST /invoke", route)
	do := func(user, path string) int {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r = r.WithContext(context.WithValue(r.Context(), userKey{}, user))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	for _, tc := range []struct {
		user, path string
		want       int
	}{
		{"alice", "/invoke?id=p1", http.StatusNoContent},
		{"alice", "/invoke?id=p2", http.StatusForbidden},
		{"", "/invoke?id=p1", http.StatusUnauthorized},
		{"alice", "/invoke", http.StatusBadRequest},
	} {
		if got := do(tc.user, tc.path); got != tc.want {
			t.Errorf("%s as %q = %d, want %d", tc.path, tc.user, got, tc.want)
		}
	}
	az.set(func(a *fakeAuthorizer) { a.err = errors.New("down") })
	if got := do("alice", "/invoke?id=p3"); got != http.StatusServiceUnavailable {
		t.Errorf("unreachable = %d, want 503", got)
	}
}

func TestHTTPRefuses(t *testing.T) {
	h := serve(t, ModeOff, nil)
	idFrom := func(*http.Request) string { return "x" }
	ok := http.NotFoundHandler()
	for name, tc := range map[string]struct {
		req    *latchkeyv1.Requirement
		idFrom func(*http.Request) string
		next   http.Handler
		want   string
	}{
		"no requirement":  {nil, nil, ok, "no requirement"},
		"unknown kind":    {&latchkeyv1.Requirement{Kind: "filament.nope", Action: read}, nil, ok, "not registered"},
		"no kind":         {&latchkeyv1.Requirement{Action: read}, nil, ok, "not registered"},
		"bad action":      {&latchkeyv1.Requirement{Kind: "filament.pipeline"}, nil, ok, "vocabulary"},
		"unsupported":     {&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: use}, idFrom, ok, "does not support use"},
		"id on read":      {&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: read}, idFrom, ok, "takes no idFrom"},
		"no id on update": {&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: update}, nil, ok, "needs idFrom"},
		"child kind":      {&latchkeyv1.Requirement{Kind: "filament.run", Action: read}, nil, ok, ""},
		"id_field":        {&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: update, IdField: "id"}, idFrom, ok, "takes no id_field"},
		"if_set":          {&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: read, IfSet: "x"}, nil, ok, "takes no id_field"},
		"no handler":      {&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: read}, nil, nil, "no handler"},
		"unknown field":   {withUnknownField(&latchkeyv1.Requirement{Kind: "filament.pipeline", Action: read}), nil, ok, "upgrade the SDK"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := h.ic.HTTP(tc.req, tc.idFrom, tc.next)
			if tc.want == "" {
				if err != nil {
					t.Errorf("err = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestConfigFromEnv(t *testing.T) {
	for _, tc := range []struct {
		mode, addr string
		idp        bool
		want       Config
		err        string
	}{
		{"", "", false, Config{Mode: ModeOff}, ""},
		{"off", "", false, Config{Mode: ModeOff}, ""},
		{"off", "", true, Config{Mode: ModeOff}, ""},
		{"shadow", "http://lk:8080", true, Config{Mode: ModeShadow, Addr: "http://lk:8080"}, ""},
		{"remote", "http://lk:8080", true, Config{Mode: ModeRemote, Addr: "http://lk:8080"}, ""},
		{"", "", true, Config{}, "LATCHKEY_MODE: must be set"},
		{"remote", "", true, Config{}, "LATCHKEY_ADDR: must be set"},
		{"shadow", "", true, Config{}, "LATCHKEY_ADDR: must be set"},
		{"remote", "http://lk:8080", false, Config{}, "needs an identity provider"},
		{"embedded", "", true, Config{Mode: ModeEmbedded}, ""},
		{"embedded", "http://lk:8080", true, Config{Mode: ModeEmbedded}, ""},
		{"embedded", "", false, Config{}, "needs an identity provider"},
		{"remote", "latchkey:8080", true, Config{}, "is not an http or https URL"},
		{"remote", "https://", true, Config{}, "is not an http or https URL"},
		{"remote", "ftp://lk:21", true, Config{}, "is not an http or https URL"},
		{"Remote", "http://lk:8080", true, Config{}, `"Remote" is not off, shadow, remote or embedded`},
		{"on", "", false, Config{}, "is not off, shadow, remote or embedded"},
	} {
		env := map[string]string{"LATCHKEY_MODE": tc.mode, "LATCHKEY_ADDR": tc.addr}
		got, err := ConfigFromEnv(func(k string) string { return env[k] }, tc.idp)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q, %q, idp %v: err = %v, want %q", tc.mode, tc.addr, tc.idp, err, tc.err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%q, %q, idp %v = %+v, %v, want %+v", tc.mode, tc.addr, tc.idp, got, err, tc.want)
		}
	}
}
