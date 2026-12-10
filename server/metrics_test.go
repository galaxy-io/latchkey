package server_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
	"github.com/galaxy-io/latchkey/server"
)

// metered is what a test reads the server's metrics from.
type metered struct{ reader *sdkmetric.ManualReader }

// meter returns a reader and the option that sends a server's metrics to it.
func meter() (metered, server.Option) {
	reader := sdkmetric.NewManualReader()
	return metered{reader}, server.WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
}

// series is one metric's data points as attributes and value. A counter's
// or gauge's value is what it reads, and a histogram's is how many
// measurements it took.
type series struct {
	attrs attribute.Set
	value float64
}

// read collects the metric called name. A metric nothing has recorded has
// no series.
func (m metered) read(t *testing.T, name string) []series {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := m.reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var out []series
	for _, scope := range rm.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != name {
				continue
			}
			switch data := metric.Data.(type) {
			case metricdata.Sum[int64]:
				for _, p := range data.DataPoints {
					out = append(out, series{p.Attributes, float64(p.Value)})
				}
			case metricdata.Gauge[int64]:
				for _, p := range data.DataPoints {
					out = append(out, series{p.Attributes, float64(p.Value)})
				}
			case metricdata.Gauge[float64]:
				for _, p := range data.DataPoints {
					out = append(out, series{p.Attributes, p.Value})
				}
			case metricdata.Histogram[float64]:
				for _, p := range data.DataPoints {
					out = append(out, series{p.Attributes, float64(p.Count)})
				}
			default:
				t.Fatalf("%s has data of type %T", name, data)
			}
		}
	}
	return out
}

// value is the series of name with exactly attrs, zero if there is none.
func (m metered) value(t *testing.T, name string, attrs ...attribute.KeyValue) float64 {
	t.Helper()
	want := attribute.NewSet(attrs...)
	for _, s := range m.read(t, name) {
		if s.attrs.Equals(&want) {
			return s.value
		}
	}
	return 0
}

// total is the sum of every series of name.
func (m metered) total(t *testing.T, name string) float64 {
	t.Helper()
	var sum float64
	for _, s := range m.read(t, name) {
		sum += s.value
	}
	return sum
}

func decided(kind, action string, allowed bool) []attribute.KeyValue {
	return []attribute.KeyValue{attribute.String("kind", kind), attribute.String("action", action), attribute.Bool("allowed", allowed)}
}

func failedAs(caller, reason string) []attribute.KeyValue {
	return []attribute.KeyValue{attribute.String("caller", caller), attribute.String("reason", reason)}
}

// Every decision is counted by kind, action and outcome, whether it came
// from Check or from a batch, and every call is timed.
func TestDecisionsAreCounted(t *testing.T) {
	m, opt := meter()
	a := seedAcme(t, opt)
	a.check(t, "filament", a.on(bob, pipeline, read, ""))
	a.check(t, "filament", a.on(bob, pipeline, update, "p2"))
	if _, err := a.authz.CheckBatch(t.Context(), as("filament", &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{
		a.on(bob, pipeline, read, ""), a.on(bob, pipeline, read, ""), a.on(bob, pipeline, update, "p1"), a.on(bob, pipeline, update, "p2"),
	}})); err != nil {
		t.Fatal(err)
	}
	const decisions = "latchkey.server.check.decisions"
	for _, c := range []struct {
		attrs []attribute.KeyValue
		want  float64
	}{
		{decided(pipeline, "read", true), 3},
		{decided(pipeline, "update", true), 1},
		{decided(pipeline, "update", false), 2},
	} {
		if got := m.value(t, decisions, c.attrs...); got != c.want {
			t.Errorf("%s%v = %v, want %v", decisions, c.attrs, got, c.want)
		}
	}
	if got := m.total(t, decisions); got != 6 {
		t.Errorf("%v decisions counted, want 6", got)
	}
	if got := m.value(t, "latchkey.server.check.duration"); got != 3 {
		t.Errorf("%v calls timed, want 3", got)
	}
}

// A failed check is counted by who called and why, timed, and decides
// nothing. Only configured owners and operators are named: everyone else
// is "other", so the callers a counter can name are bounded by
// configuration. A kind nobody registered never becomes an attribute.
func TestCheckErrorsAreCounted(t *testing.T) {
	m, opt := meter()
	a := seedAcme(t, opt)
	failing := func(token string, req *latchkeyv1.CheckRequest, want connect.Code) {
		t.Helper()
		if _, err := a.authz.Check(t.Context(), as(token, req)); codeOf(err) != want {
			t.Fatalf("Check as %q = %v, want %v", token, err, want)
		}
	}
	failing("filament", a.on(bob, "made.up", read, ""), connect.CodeInvalidArgument)
	failing("filament", a.on(bob, "made.up", read, ""), connect.CodeInvalidArgument)
	failing("alice", a.on(bob, pipeline, read, ""), connect.CodePermissionDenied)
	failing("no-such-token", a.on(bob, pipeline, read, ""), connect.CodeUnauthenticated)
	if _, err := a.authz.CheckBatch(t.Context(), as("ops", checkBob(a))); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("CheckBatch as ops = %v, want permission denied", err)
	}
	// Another RPC's failure is not a check error.
	if _, err := a.domains.RetireKind(t.Context(), as("alice", &latchkeyv1.RetireKindRequest{Kind: pipeline})); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("RetireKind as alice = %v, want permission denied", err)
	}
	// Embedded callers skip the HTTP path and are counted all the same.
	local := a.srv.Local(identity.Caller{Subject: filament})
	if _, err := local.CheckBatch(t.Context(), connect.NewRequest(&latchkeyv1.CheckBatchRequest{
		Checks: []*latchkeyv1.CheckRequest{a.on(bob, "made.up", read, "")},
	})); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("local CheckBatch = %v, want invalid argument", err)
	}

	const errs = "latchkey.server.check.errors"
	for _, c := range []struct {
		attrs []attribute.KeyValue
		want  float64
	}{
		{failedAs("filament", "invalid_argument"), 3},
		{failedAs("other", "permission_denied"), 1},
		{failedAs("unauthenticated", "unauthenticated"), 1},
		{failedAs("ops", "permission_denied"), 1},
	} {
		if got := m.value(t, errs, c.attrs...); got != c.want {
			t.Errorf("%s%v = %v, want %v", errs, c.attrs, got, c.want)
		}
	}
	if got := m.total(t, errs); got != 6 {
		t.Errorf("%v errors counted, want 6", got)
	}
	if got := m.total(t, "latchkey.server.check.decisions"); got != 0 {
		t.Errorf("%v decisions counted for calls that failed, want 0", got)
	}
}

// A check that asks for a revision the database never reached denies with
// a revision timeout. It is counted as one, by caller, and decides nothing.
func TestRevisionTimeoutsAreCounted(t *testing.T) {
	m, opt := meter()
	a := seedAcme(t, opt)
	ahead := a.on(bob, pipeline, read, "")
	ahead.MinRevision = a.rev + 100
	if d := a.check(t, "filament", ahead); d.GetReason() != latchkeyv1.DenyReason_DENY_REASON_REVISION_TIMEOUT {
		t.Fatalf("decision = %v, want a revision timeout", d)
	}
	if _, err := a.authz.CheckBatch(t.Context(), as("filament", &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{ahead, ahead}})); err != nil {
		t.Fatal(err)
	}
	if got := m.value(t, "latchkey.server.check.errors", failedAs("filament", "revision_timeout")...); got != 2 {
		t.Errorf("%v revision timeouts counted, want one per call", got)
	}
	if got := m.total(t, "latchkey.server.check.decisions"); got != 0 {
		t.Errorf("%v decisions counted for checks that timed out, want 0", got)
	}
}

// A missing tenant is counted as a deny and, once per call, as an error by
// caller, so a misconfigured product still shows. A retired kind is a deny
// like any other.
func TestMissingTenantsAreCounted(t *testing.T) {
	m, opt := meter()
	a := seedAcme(t, opt)
	elsewhere := a.on(bob, pipeline, read, "")
	elsewhere.Tenant, elsewhere.MinRevision = "initech", 0
	a.check(t, "filament", elsewhere)
	if _, err := a.authz.CheckBatch(t.Context(), as("filament", &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{elsewhere, elsewhere}})); err != nil {
		t.Fatal(err)
	}
	a.check(t, "filament", a.on(bob, legacy, read, ""))

	if got := m.value(t, "latchkey.server.check.errors", failedAs("filament", "tenant_not_provisioned")...); got != 2 {
		t.Errorf("%v missing tenants counted as errors, want one per call", got)
	}
	if got := m.total(t, "latchkey.server.check.errors"); got != 2 {
		t.Errorf("%v errors counted, want only the missing tenants", got)
	}
	const decisions = "latchkey.server.check.decisions"
	if got := m.value(t, decisions, decided(pipeline, "read", false)...); got != 3 {
		t.Errorf("%v denies counted in the missing tenant, want 3", got)
	}
	if got := m.value(t, decisions, decided(legacy, "read", false)...); got != 1 {
		t.Errorf("%v denies counted on the retired kind, want 1", got)
	}
}

// The snapshot's size and age are reported while Run runs, and every load
// is timed by scope.
func TestSnapshotIsMeasured(t *testing.T) {
	m, opt := meter()
	seedAcme(t, opt)
	if got := m.value(t, "latchkey.server.snapshot.tenants"); got != 1 {
		t.Errorf("snapshot.tenants = %v, want 1", got)
	}
	ages := m.read(t, "latchkey.server.snapshot.age")
	if len(ages) != 1 || ages[0].value < 0 || ages[0].value > time.Minute.Seconds() {
		t.Errorf("snapshot.age = %+v, want one value of a few seconds at most", ages)
	}
	const reloads = "latchkey.server.snapshot.reload.duration"
	for _, scope := range []string{"full", "tenant", "kinds"} {
		if got := m.value(t, reloads, attribute.String("scope", scope)); got < 1 {
			t.Errorf("no %s load was timed", scope)
		}
	}
}

// A user saved just in time is counted once saved.
func TestJustInTimeSavesAreCounted(t *testing.T) {
	m, opt := meter()
	a := seedAcme(t, opt)
	a.check(t, "filament", a.on(engine.Subject{Type: engine.User, ID: "carol"}, pipeline, read, ""))
	deadline := time.Now().Add(2 * time.Second)
	for m.value(t, "latchkey.server.jit.subjects") != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("jit.subjects = %v, want 1", m.value(t, "latchkey.server.jit.subjects"))
		}
		time.Sleep(10 * time.Millisecond)
	}
}
