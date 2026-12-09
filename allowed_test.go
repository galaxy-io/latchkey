package latchkey

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
)

func asUser(t *testing.T, user string) context.Context {
	return context.WithValue(t.Context(), userKey{}, user)
}

// Answers come back in order, one per check, from one batch. A deny is
// false, and every id is asked about as given.
func TestAllowedAnswersEachCheck(t *testing.T) {
	for _, mode := range []Mode{ModeRemote, ModeEmbedded} {
		t.Run(mode.String(), func(t *testing.T) {
			az := newAuthorizer("filament.pipeline/read/", "filament.pipeline/invoke/new-id")
			h := serve(t, mode, az)
			got, err := h.ic.Allowed(asUser(t, "alice"), []Check{
				{Kind: "filament.pipeline", Action: read},
				{Kind: "filament.pipeline", Action: update, ResourceID: "p1"},
				{Kind: "filament.pipeline", Action: invoke, ResourceID: "new-id"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := []bool{true, false, true}; !slices.Equal(got, want) {
				t.Errorf("Allowed = %v, want %v", got, want)
			}
			want := [][]string{{"filament.pipeline/read/", "filament.pipeline/update/p1", "filament.pipeline/invoke/new-id"}}
			if calls := az.calls(); !equalBatches(calls, want) {
				t.Errorf("checks = %v, want %v", calls, want)
			}
		})
	}
}

// Off and shadow mode refuse nothing, so every check is allowed without
// asking, and off mode needs no caller.
func TestAllowedInModesThatDoNotEnforce(t *testing.T) {
	for _, tc := range []struct {
		mode Mode
		user string
	}{{ModeOff, ""}, {ModeShadow, "alice"}} {
		t.Run(tc.mode.String(), func(t *testing.T) {
			az := newAuthorizer()
			h := serve(t, tc.mode, az)
			got, err := h.ic.Allowed(asUser(t, tc.user), []Check{
				{Kind: "filament.pipeline", Action: read},
				{Kind: "filament.pipeline", Action: del, ResourceID: "p1"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := []bool{true, true}; !slices.Equal(got, want) {
				t.Errorf("Allowed = %v, want %v", got, want)
			}
			if calls := az.calls(); len(calls) != 0 {
				t.Errorf("asked Latchkey: %v", calls)
			}
		})
	}
}

// Wrong checks are refused in every mode, before Latchkey is asked.
func TestAllowedRefusesWrongChecks(t *testing.T) {
	tooMany := make([]Check, maxChecks+1)
	for i := range tooMany {
		tooMany[i] = Check{Kind: "filament.pipeline", Action: update, ResourceID: fmt.Sprint("p", i)}
	}
	for name, checks := range map[string][]Check{
		"too many checks":        tooMany,
		"an undeclared kind":     {{Kind: "filament.nope", Action: read}},
		"an unsupported action":  {{Kind: "filament.setting", Action: invoke, ResourceID: "s1"}},
		"no id where one is due": {{Kind: "filament.pipeline", Action: update}},
		"an id on read":          {{Kind: "filament.pipeline", Action: read, ResourceID: "p1"}},
		"an id on create":        {{Kind: "filament.pipeline", Action: create, ResourceID: "p1"}},
		"a child kind directly":  {{Kind: "filament.step", Action: update, ResourceID: "s1"}},
	} {
		for _, mode := range []Mode{ModeOff, ModeShadow, ModeRemote, ModeEmbedded} {
			t.Run(name+"/"+mode.String(), func(t *testing.T) {
				az := newAuthorizer()
				h := serve(t, mode, az)
				// A child kind with a resource action, which enf.v1 does not declare.
				h.ic.kinds["filament.step"] = child("filament.step", "filament.pipeline", read, update)
				_, err := h.ic.Allowed(asUser(t, "alice"), checks)
				wantCode(t, err, connect.CodeInvalidArgument)
				if calls := az.calls(); len(calls) != 0 {
					t.Errorf("asked Latchkey: %v", calls)
				}
			})
		}
	}
}

// Exactly 1,000 checks is within the limit.
func TestAllowedAtTheLimit(t *testing.T) {
	h := serve(t, ModeRemote, newAuthorizer())
	checks := make([]Check, maxChecks)
	for i := range checks {
		checks[i] = Check{Kind: "filament.pipeline", Action: update, ResourceID: fmt.Sprint("p", i)}
	}
	got, err := h.ic.Allowed(asUser(t, "alice"), checks)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != maxChecks {
		t.Errorf("%d answers, want %d", len(got), maxChecks)
	}
}

func TestAllowedNeedsACaller(t *testing.T) {
	for _, user := range []string{"", "typeless:user:alice"} {
		for _, mode := range []Mode{ModeRemote, ModeEmbedded} {
			t.Run(fmt.Sprintf("%q/%s", user, mode), func(t *testing.T) {
				az := newAuthorizer("filament.pipeline/read/")
				h := serve(t, mode, az)
				_, err := h.ic.Allowed(asUser(t, user), []Check{{Kind: "filament.pipeline", Action: read}})
				wantCode(t, err, connect.CodeUnauthenticated)
				if calls := az.calls(); len(calls) != 0 {
					t.Errorf("asked Latchkey: %v", calls)
				}
			})
		}
	}
}

func TestAllowedWithNoChecks(t *testing.T) {
	az := newAuthorizer()
	h := serve(t, ModeRemote, az)
	got, err := h.ic.Allowed(asUser(t, "alice"), nil)
	if err != nil || len(got) != 0 {
		t.Errorf("Allowed = %v, %v, want no answers", got, err)
	}
	if calls := az.calls(); len(calls) != 0 {
		t.Errorf("asked Latchkey: %v", calls)
	}
}

// Every failure to ask is Unavailable, and never says why.
func TestAllowedFailsClosed(t *testing.T) {
	for name, f := range map[string]func(*fakeAuthorizer){
		"error":         func(a *fakeAuthorizer) { a.err = errors.New("down") },
		"timeout":       func(a *fakeAuthorizer) { a.block = true },
		"short results": func(a *fakeAuthorizer) { a.short = true },
		"panic":         func(a *fakeAuthorizer) { a.panics = true },
		"no answer":     func(a *fakeAuthorizer) { a.empty = true },
		"late allow":    func(a *fakeAuthorizer) { a.late = true },
	} {
		t.Run(name, func(t *testing.T) {
			az := newAuthorizer("filament.pipeline/update/p1")
			az.set(f)
			h := serve(t, ModeRemote, az, WithCheckTimeout(20*time.Millisecond))
			got, err := h.ic.Allowed(asUser(t, "alice"), []Check{{Kind: "filament.pipeline", Action: update, ResourceID: "p1"}})
			wantCode(t, err, connect.CodeUnavailable)
			if got != nil {
				t.Errorf("answers with an error: %v", got)
			}
			if err != nil && !errors.Is(err, errCheckFailed) {
				t.Errorf("the caller sees the cause: %v", err)
			}
		})
	}
}

// A revocation Allowed sees makes the interceptor's older cached allow stale,
// so the revoked request is asked about again and denied.
func TestAllowedMakesOlderCachedDecisionsStale(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1")
	az.set(func(a *fakeAuthorizer) { a.revision = 1 })
	h := serve(t, ModeRemote, az)
	wantCode(t, h.call(pUpdate, "alice", id("p1")), 0) // cached at revision 1

	az.set(func(a *fakeAuthorizer) { a.allowed = map[string]bool{}; a.revision = 2 })
	got, err := h.ic.Allowed(asUser(t, "alice"), []Check{{Kind: "filament.pipeline", Action: update, ResourceID: "p1"}})
	if err != nil || !slices.Equal(got, []bool{false}) {
		t.Fatalf("Allowed = %v, %v, want [false]", got, err)
	}
	wantCode(t, h.call(pUpdate, "alice", id("p1")), connect.CodePermissionDenied)
}

// The decision cache is neither read nor filled, so a self-check never
// answers from a decision older than the one Latchkey would make now.
func TestAllowedSkipsTheCache(t *testing.T) {
	az := newAuthorizer("filament.pipeline/update/p1")
	h := serve(t, ModeRemote, az)
	checks := []Check{{Kind: "filament.pipeline", Action: update, ResourceID: "p1"}}
	for range 2 {
		if _, err := h.ic.Allowed(asUser(t, "alice"), checks); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(az.calls()); n != 2 {
		t.Errorf("%d batches, want 2", n)
	}
	if h.ic.cache.len() != 0 {
		t.Errorf("the cache holds %d decisions", h.ic.cache.len())
	}
}
