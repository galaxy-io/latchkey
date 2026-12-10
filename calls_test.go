package latchkey

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
)

func many(ids ...string) *latchkeyv1.CheckBatchRequest {
	msg := &latchkeyv1.CheckBatchRequest{}
	for _, id := range ids {
		msg.Checks = append(msg.Checks, &latchkeyv1.CheckRequest{ResourceId: id})
	}
	return msg
}

// Each call is answered from its own annotations, and every call's checks go
// to Latchkey in one batch, each check once.
func TestAllowedCallsAnswersEachCall(t *testing.T) {
	for _, mode := range []Mode{ModeRemote, ModeEmbedded} {
		t.Run(mode.String(), func(t *testing.T) {
			az := newAuthorizer("filament.pipeline/read/", "filament.pipeline/update/p1", "filament.pipeline/invoke/pipe-acme")
			h := serve(t, mode, az)
			got, err := h.ic.AllowedCalls(asUser(t, "alice"), []Call{
				{Procedure: pGet, Request: id("")},
				{Procedure: pUpdate, Request: id("p1")},
				{Procedure: pUpdate, Request: id("p2")},
				{Procedure: pUpdateMany, Request: many("p1", "p2")},
				{Procedure: pSignal, Request: id("run-1")},
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := []bool{true, true, false, false, true}; !slices.Equal(got, want) {
				t.Errorf("AllowedCalls = %v, want %v", got, want)
			}
			want := [][]string{{"filament.pipeline/read/", "filament.pipeline/update/p1", "filament.pipeline/update/p2", "filament.pipeline/invoke/pipe-acme"}}
			if calls := az.calls(); !equalBatches(calls, want) {
				t.Errorf("checks = %v, want %v", calls, want)
			}
		})
	}
}

// if_set and unless_set pick the requirement, as on the real call.
func TestAllowedCallsFollowsConditions(t *testing.T) {
	az := newAuthorizer("filament.pipeline/read/")
	h := serve(t, ModeRemote, az)
	got, err := h.ic.AllowedCalls(asUser(t, "alice"), []Call{
		{Procedure: pCond, Request: id("p1")},
		{Procedure: pCond, Request: &latchkeyv1.CheckRequest{ResourceId: "p1", Subject: &latchkeyv1.Subject{Id: "x"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []bool{true, false}; !slices.Equal(got, want) {
		t.Errorf("AllowedCalls = %v, want %v", got, want)
	}
}

// public and authenticated calls are allowed without asking Latchkey.
func TestAllowedCallsWithoutChecks(t *testing.T) {
	az := newAuthorizer()
	h := serve(t, ModeRemote, az)
	got, err := h.ic.AllowedCalls(asUser(t, "alice"), []Call{
		{Procedure: pLogin, Request: id("")},
		{Procedure: pSession, Request: id("")},
		{Procedure: callCheckProcedure, Request: &latchkeyv1.CheckCallsRequest{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []bool{true, true, true}; !slices.Equal(got, want) {
		t.Errorf("AllowedCalls = %v, want %v", got, want)
	}
	if calls := az.calls(); len(calls) != 0 {
		t.Errorf("asked Latchkey: %v", calls)
	}
}

// A call the interceptor would refuse for its request is false, and the
// other calls are still answered.
func TestAllowedCallsRefusedRequestsAreFalse(t *testing.T) {
	az := newAuthorizer("filament.pipeline/read/")
	h := serve(t, ModeRemote, az)
	got, err := h.ic.AllowedCalls(asUser(t, "alice"), []Call{
		{Procedure: pUpdate, Request: id("")},           // an empty id
		{Procedure: pSignal, Request: id("no-such")},    // a run with no parent
		{Procedure: pSignal, Request: id("run-empty")},  // a parent that resolves to nothing
		{Procedure: pUpdateMany, Request: many()},       // names nothing to check
		{Procedure: pUpdateMany, Request: many("", "")}, // only empty ids in a list
		{Procedure: pGet, Request: id("")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []bool{false, false, false, false, false, true}; !slices.Equal(got, want) {
		t.Errorf("AllowedCalls = %v, want %v", got, want)
	}
	if want := [][]string{{"filament.pipeline/read/"}}; !equalBatches(az.calls(), want) {
		t.Errorf("checks = %v, want %v", az.calls(), want)
	}
}

// Off and shadow mode refuse nothing, so every call is allowed without
// asking, and off mode needs no caller.
func TestAllowedCallsInModesThatDoNotEnforce(t *testing.T) {
	for _, tc := range []struct {
		mode Mode
		user string
	}{{ModeOff, ""}, {ModeShadow, "alice"}} {
		t.Run(tc.mode.String(), func(t *testing.T) {
			az := newAuthorizer()
			h := serve(t, tc.mode, az)
			got, err := h.ic.AllowedCalls(asUser(t, tc.user), []Call{
				{Procedure: pUpdate, Request: id("p1")},
				{Procedure: pUpdate, Request: id("")},
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := []bool{true, true}; !slices.Equal(got, want) {
				t.Errorf("AllowedCalls = %v, want %v", got, want)
			}
			if calls := az.calls(); len(calls) != 0 {
				t.Errorf("asked Latchkey: %v", calls)
			}
		})
	}
}

// Wrong calls are refused in every mode, before Latchkey is asked.
func TestAllowedCallsRefusesWrongCalls(t *testing.T) {
	ids := func(n int, prefix string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprint(prefix, i)
		}
		return out
	}
	tooMany := make([]Call, maxChecks+1)
	for i := range tooMany {
		tooMany[i] = Call{Procedure: pGet, Request: id("")}
	}
	for name, calls := range map[string][]Call{
		"too many calls":              tooMany,
		"too many checks in all":      {{Procedure: pUpdateMany, Request: many(ids(600, "a")...)}, {Procedure: pUpdateMany, Request: many(ids(600, "b")...)}},
		"an unregistered method":      {{Procedure: pUnknown, Request: id("")}},
		"a request of the wrong type": {{Procedure: pUpdateMany, Request: id("p1")}},
		"no request":                  {{Procedure: pGet}},
	} {
		for _, mode := range []Mode{ModeOff, ModeShadow, ModeRemote, ModeEmbedded} {
			t.Run(name+"/"+mode.String(), func(t *testing.T) {
				if name == "too many checks in all" && !mode.enforces() {
					t.Skip("counting checks needs a mode that asks")
				}
				az := newAuthorizer()
				h := serve(t, mode, az)
				_, err := h.ic.AllowedCalls(asUser(t, "alice"), calls)
				wantCode(t, err, connect.CodeInvalidArgument)
				if calls := az.calls(); len(calls) != 0 {
					t.Errorf("asked Latchkey: %v", calls)
				}
			})
		}
	}
}

// A public call needs no caller, but any other call does.
func TestAllowedCallsPublicNeedsNoCaller(t *testing.T) {
	az := newAuthorizer("filament.pipeline/read/")
	h := serve(t, ModeRemote, az)
	got, err := h.ic.AllowedCalls(t.Context(), []Call{{Procedure: pLogin, Request: id("")}})
	if err != nil || !slices.Equal(got, []bool{true}) {
		t.Errorf("AllowedCalls(public) = %v, %v", got, err)
	}
	_, err = h.ic.AllowedCalls(t.Context(), []Call{{Procedure: pLogin, Request: id("")}, {Procedure: pSession, Request: id("")}})
	wantCode(t, err, connect.CodeUnauthenticated)
	_, err = h.ic.AllowedCalls(asUser(t, "typeless:bob"), []Call{{Procedure: pGet, Request: id("")}})
	wantCode(t, err, connect.CodeUnauthenticated)
}

// Streams are answered as the interceptor checks them: a server stream reads
// its request, and client and bidirectional streams check the tenant only.
func TestAllowedCallsStreams(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1", "filament.pipeline/read/")
	h := serve(t, ModeRemote, az)
	got, err := h.ic.AllowedCalls(asUser(t, "alice"), []Call{
		{Procedure: pTail, Request: id("p1")},
		{Procedure: pUpload, Request: id("p1")},
		{Procedure: pChat, Request: id("p1")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []bool{true, false, true}; !slices.Equal(got, want) {
		t.Errorf("AllowedCalls = %v, want %v", got, want)
	}
}

// A decision the interceptor cached is not reused: the answer is fresh.
func TestAllowedCallsSkipsTheDecisionCache(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1")
	h := serve(t, ModeRemote, az)
	if err := h.call(pUpdate, "alice", id("p1")); err != nil {
		t.Fatal(err)
	}
	az.set(func(a *fakeAuthorizer) { a.allowed = map[string]bool{} })
	got, err := h.ic.AllowedCalls(asUser(t, "alice"), []Call{{Procedure: pUpdate, Request: id("p1")}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []bool{false}) {
		t.Errorf("AllowedCalls = %v, want a fresh deny", got)
	}
	if n := len(az.calls()); n != 2 {
		t.Errorf("asked Latchkey %d times, want 2", n)
	}
}

// No calls is no answers and no question to Latchkey.
func TestAllowedCallsWithNoCalls(t *testing.T) {
	az := newAuthorizer()
	h := serve(t, ModeRemote, az)
	got, err := h.ic.AllowedCalls(asUser(t, "alice"), nil)
	if err != nil || len(got) != 0 {
		t.Errorf("AllowedCalls(nil) = %v, %v", got, err)
	}
	if calls := az.calls(); len(calls) != 0 {
		t.Errorf("asked Latchkey: %v", calls)
	}
}

// Without a caller, or when Latchkey cannot answer, the check fails rather
// than allowing.
func TestAllowedCallsFailsClosed(t *testing.T) {
	calls := []Call{{Procedure: pGet, Request: id("")}}

	h := serve(t, ModeRemote, newAuthorizer("filament.pipeline/read/"))
	_, err := h.ic.AllowedCalls(t.Context(), calls)
	wantCode(t, err, connect.CodeUnauthenticated)

	az := newAuthorizer("filament.pipeline/read/")
	az.err = connect.NewError(connect.CodeInternal, fmt.Errorf("down"))
	h = serve(t, ModeRemote, az)
	_, err = h.ic.AllowedCalls(asUser(t, "alice"), calls)
	wantCode(t, err, connect.CodeUnavailable)
}

// callChecker mounts CallCheckService behind ic and returns a client that
// calls it as user, or with no caller when user is empty.
func callChecker(t *testing.T, h *harness, user string) latchkeyv1connect.CallCheckServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	if err := HandleCallCheck(mux, h.ic); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	}))
	t.Cleanup(srv.Close)
	return latchkeyv1connect.NewCallCheckServiceClient(srv.Client(), srv.URL)
}

func encoded(t *testing.T, procedure string, msg proto.Message) *latchkeyv1.Call {
	t.Helper()
	b, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	return &latchkeyv1.Call{Procedure: procedure, Request: b}
}

// Over the wire, CallCheckService decodes each request against its method's
// input and answers as AllowedCalls does, with whether access is enforced.
func TestCallCheckService(t *testing.T) {
	for _, tc := range []struct {
		mode     Mode
		want     []bool
		enforced bool
	}{
		{ModeRemote, []bool{true, false, false}, true},
		{ModeShadow, []bool{true, true, true}, false},
	} {
		t.Run(tc.mode.String(), func(t *testing.T) {
			h := serve(t, tc.mode, newAuthorizer("filament.pipeline/update/p1"))
			resp, err := callChecker(t, h, "alice").CheckCalls(t.Context(), connect.NewRequest(&latchkeyv1.CheckCallsRequest{Calls: []*latchkeyv1.Call{
				encoded(t, pUpdate, id("p1")),
				encoded(t, pUpdate, id("p2")),
				encoded(t, pUpdateMany, many("p1", "p2")),
			}}))
			if err != nil {
				t.Fatal(err)
			}
			if got := resp.Msg.GetAllowed(); !slices.Equal(got, tc.want) {
				t.Errorf("allowed = %v, want %v", got, tc.want)
			}
			if resp.Msg.GetEnforced() != tc.enforced {
				t.Errorf("enforced = %v, want %v", resp.Msg.GetEnforced(), tc.enforced)
			}
		})
	}
}

// The service needs a caller where access is enforced, and refuses a request
// it cannot decode or a method the product did not register.
func TestCallCheckServiceRefuses(t *testing.T) {
	h := serve(t, ModeRemote, newAuthorizer("filament.pipeline/read/"))
	check := func(user string, calls ...*latchkeyv1.Call) error {
		_, err := callChecker(t, h, user).CheckCalls(t.Context(), connect.NewRequest(&latchkeyv1.CheckCallsRequest{Calls: calls}))
		return err
	}
	wantCode(t, check("", encoded(t, pGet, id(""))), connect.CodeUnauthenticated)
	wantCode(t, check("alice", &latchkeyv1.Call{Procedure: pGet, Request: []byte{0xff, 0xff}}), connect.CodeInvalidArgument)
	wantCode(t, check("alice", encoded(t, pUnknown, id(""))), connect.CodeInvalidArgument)
	wantCode(t, check("alice", encoded(t, "/enf.v1.Nothing/Here", id(""))), connect.CodeInvalidArgument)
	tooMany := make([]*latchkeyv1.Call, maxChecks+1)
	for i := range tooMany {
		tooMany[i] = encoded(t, pGet, id(""))
	}
	wantCode(t, check("alice", tooMany...), connect.CodeInvalidArgument)
}

// HandleCallCheck refuses no interceptor.
func TestHandleCallCheckNeedsAnInterceptor(t *testing.T) {
	if err := HandleCallCheck(http.NewServeMux(), nil); err == nil {
		t.Error("mounted with no Interceptor")
	}
}
