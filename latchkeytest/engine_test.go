package latchkeytest

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/galaxy-io/latchkey"
	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

const (
	read   = latchkeyv1.Action_ACTION_READ
	update = latchkeyv1.Action_ACTION_UPDATE
	thing  = "probe.thing"
)

func probeRegistration(t *testing.T) *latchkey.Registration {
	t.Helper()
	reg, err := latchkey.NewRegistration("probe", "1.0.0", []protoreflect.ServiceDescriptor{probeFile.Services().ByName("Covered")})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// ask is one check in acme, as the interceptor sends it.
func ask(t *testing.T, e *Engine, subject string, kind string, action latchkeyv1.Action, id string) (bool, error) {
	t.Helper()
	typ, sid, _ := strings.Cut(subject, ":")
	st := latchkeyv1.SubjectType_SUBJECT_TYPE_USER
	if typ == "service" {
		st = latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE
	}
	resp, err := e.CheckBatch(t.Context(), connect.NewRequest(&latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{
		{Tenant: "acme", Subject: &latchkeyv1.Subject{Type: st, Id: sid}, Kind: kind, Action: action, ResourceId: id},
	}}))
	if err != nil {
		return false, err
	}
	return resp.Msg.GetResults()[0].GetAllowed(), nil
}

func allowed(t *testing.T, e *Engine, subject string, action latchkeyv1.Action, id string) bool {
	t.Helper()
	ok, err := ask(t, e, subject, thing, action, id)
	if err != nil {
		t.Fatalf("%s %v %q: %v", subject, action, id, err)
	}
	return ok
}

// The Engine answers as Latchkey does: from grants, the tenant's defaults
// and the real rules.
func TestEngine(t *testing.T) {
	e := NewEngine(t, probeRegistration(t))
	e.Grant(t, "acme", "user:alice", thing, update, "p1")
	e.Grant(t, "acme", "user:alice", thing, update, "p3") // a stored subject, a role made already
	e.Grant(t, "acme", "user:bob", thing, update, "")
	e.Grant(t, "acme", "service:robot", thing, update, "p2")
	for _, tc := range []struct {
		subject string
		action  latchkeyv1.Action
		id      string
		want    bool
	}{
		{"user:alice", update, "p1", true},
		{"user:alice", update, "p2", false},
		{"user:alice", update, "p3", true},
		{"user:bob", update, "p2", true}, // granted on every thing
		{"service:robot", update, "p2", true},
		{"user:carol", read, "", true},            // every user reads through Everyone
		{"user:carol", update, "p1", false},       // and nothing more
		{"service:stranger", read, "", false},     // a service must be stored
		{"user:latchkeytest", update, "p1", true}, // the Admin Grant writes as
	} {
		if got := allowed(t, e, tc.subject, tc.action, tc.id); got != tc.want {
			t.Errorf("%s %v %q = %v, want %v", tc.subject, tc.action, tc.id, got, tc.want)
		}
	}

	e.Revoke(t, "acme", "user:bob", thing, update, "")
	if allowed(t, e, "user:bob", update, "p2") {
		t.Error("Revoke left bob's grant")
	}

	if _, err := e.PurgeResource(t.Context(), connect.NewRequest(&latchkeyv1.PurgeResourceRequest{Tenant: "acme", Kind: thing, ResourceId: "p1"})); err != nil {
		t.Fatal(err)
	}
	if allowed(t, e, "user:alice", update, "p1") {
		t.Error("the purge left alice's grant on p1")
	}
	if got := e.Purged(); !slices.Equal(got, []Purge{{"acme", thing, "p1"}}) {
		t.Errorf("Purged = %v", got)
	}
	e.Revoke(t, "acme", "user:alice", thing, update, "p1") // purged already: nothing to revoke

	// What real Latchkey refuses, the Engine refuses.
	if _, err := ask(t, e, "user:alice", "probe.typo", read, ""); err == nil {
		t.Error("an unknown kind was answered")
	}
	if _, err := ask(t, e, "user:alice", thing, update, ""); err == nil {
		t.Error("update with no resource id was answered")
	}
}

// fatals is a testing.TB that keeps what a Fatalf reported and ends the
// goroutine, as the real one does.
type fatals struct {
	testing.TB
	msg string
}

func (f *fatals) Helper() {}

func (f *fatals) Fatalf(format string, args ...any) {
	f.msg = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// Grant fails the test on what Latchkey refuses, such as read on one
// resource: read is checked on the tenant, so no binding could grant it.
func TestGrantFailsOnWhatLatchkeyRefuses(t *testing.T) {
	e := NewEngine(t, probeRegistration(t))
	for name, grant := range map[string]func(tb testing.TB){
		"read on one resource":   func(tb testing.TB) { e.Grant(tb, "acme", "user:alice", thing, read, "p1") },
		"an unknown kind":        func(tb testing.TB) { e.Grant(tb, "acme", "user:alice", "probe.typo", update, "") },
		"a subject with no type": func(tb testing.TB) { e.Grant(tb, "acme", "alice", thing, update, "") },
	} {
		f := &fatals{TB: t}
		done := make(chan struct{})
		go func() {
			defer close(done)
			grant(f)
		}()
		<-done
		if f.msg == "" {
			t.Errorf("%s: Grant did not fail the test", name)
		}
	}
}

// Tenants are apart: a grant in acme allows nothing in initech.
func TestEngineTenants(t *testing.T) {
	e := NewEngine(t, probeRegistration(t))
	e.Grant(t, "acme", "user:alice", thing, update, "")
	e.Grant(t, "initech", "user:ivan", thing, update, "")
	resp, err := e.CheckBatch(t.Context(), connect.NewRequest(&latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{{
		Tenant: "initech", Subject: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "alice"},
		Kind: thing, Action: update, ResourceId: "p1",
	}}}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.GetResults()[0].GetAllowed() {
		t.Error("alice's grant in acme allowed her in initech")
	}
}
