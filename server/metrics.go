package server

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

// instrumentation is the name the server's metrics carry.
const instrumentation = "github.com/galaxy-io/latchkey/server"

// WithMeterProvider sets where the server's metrics go. The default is the
// global OpenTelemetry provider, so a process that sets none records
// nothing.
func WithMeterProvider(p metric.MeterProvider) Option {
	return func(s *Server) { s.meters = p }
}

// What found a change made through another replica. Almost every one
// should arrive by notification. Those found by poll or resync were not
// delivered.
const (
	sourceNotify = "notify"
	sourcePoll   = "poll"
	sourceResync = "resync"
)

// Callers the error counter does not name: anyone who is not a configured
// owner or operator, and a request that did not authenticate.
const (
	callerOther           = "other"
	callerUnauthenticated = "unauthenticated"
)

// metrics is the server's instruments. No attribute takes a value a caller
// chooses freely, so the series stay bounded: kinds are registered ones,
// callers are configured ones, and nothing is per tenant.
type metrics struct {
	meter          metric.Meter
	checkDuration  metric.Float64Histogram
	decisions      metric.Int64Counter
	checkErrors    metric.Int64Counter
	reloadDuration metric.Float64Histogram
	changes        metric.Int64Counter
	jitSubjects    metric.Int64Counter
	snapshotAge    metric.Float64ObservableGauge
	tenants        metric.Int64ObservableGauge
	// named are the services the error counter names: every configured
	// owner and operator.
	named map[engine.Subject]bool
}

func newMetrics(p metric.MeterProvider, authority Authority) *metrics {
	if p == nil {
		p = otel.GetMeterProvider()
	}
	m := &metrics{meter: p.Meter(instrumentation), named: map[engine.Subject]bool{}}
	for _, owner := range authority.Owners {
		m.named[owner] = true
	}
	for _, operator := range authority.Operators {
		m.named[operator] = true
	}
	// Errors leave a no-op instrument, and metrics never fail a request.
	m.checkDuration, _ = m.meter.Float64Histogram("latchkey.server.check.duration",
		metric.WithUnit("s"), metric.WithDescription("Time a Check or CheckBatch call took in its handler, once authenticated and admitted"),
		metric.WithExplicitBucketBoundaries(0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5))
	m.decisions, _ = m.meter.Int64Counter("latchkey.server.check.decisions",
		metric.WithDescription("Decisions made, by kind, action and whether allowed"))
	m.checkErrors, _ = m.meter.Int64Counter("latchkey.server.check.errors",
		metric.WithDescription("Check and CheckBatch calls that failed, by caller and reason"))
	m.reloadDuration, _ = m.meter.Float64Histogram("latchkey.server.snapshot.reload.duration",
		metric.WithUnit("s"), metric.WithDescription("Time a snapshot load from the database took, by scope"),
		metric.WithExplicitBucketBoundaries(0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10))
	m.changes, _ = m.meter.Int64Counter("latchkey.server.snapshot.changes",
		metric.WithDescription("Changes made through other replicas that this one picked up, by what found them"))
	m.jitSubjects, _ = m.meter.Int64Counter("latchkey.server.jit.subjects",
		metric.WithDescription("Just-in-time users saved for the first time"))
	m.snapshotAge, _ = m.meter.Float64ObservableGauge("latchkey.server.snapshot.age",
		metric.WithUnit("s"), metric.WithDescription("Time since the least recently confirmed tenant was confirmed against the database"))
	m.tenants, _ = m.meter.Int64ObservableGauge("latchkey.server.snapshot.tenants",
		metric.WithDescription("Tenants the snapshot holds"))
	return m
}

// timeCheck records how long a Check or CheckBatch call that began at start
// took in its handler, whatever its outcome. A call refused before the
// handler is counted as an error and not timed. It is meant to be deferred.
func (m *metrics) timeCheck(ctx context.Context, start time.Time) {
	m.checkDuration.Record(ctx, time.Since(start).Seconds())
}

// reloaded records one snapshot load.
func (m *metrics) reloaded(scope string, took time.Duration) {
	m.reloadDuration.Record(context.Background(), took.Seconds(), metric.WithAttributes(attribute.String("scope", scope)))
}

// changed records that source found a change, if the snapshot is no longer
// before. A reload that something else ran in the meantime counts for
// source too, so a change can on rare occasions be counted twice.
func (s *Server) changed(ctx context.Context, before *engine.Snapshot, source string) {
	if s.snap.Current() != before {
		s.metrics.changes.Add(ctx, 1, metric.WithAttributes(attribute.String("source", source)))
	}
}

// decision is what the decision counter counts by.
type decision struct {
	kind    string
	action  engine.Action
	allowed bool
}

// decided records n decisions that came out as d. Unregistered kinds never
// get here: the engine refuses them before it decides.
func (m *metrics) decided(ctx context.Context, d decision, n int64) {
	if !m.decisions.Enabled(ctx) {
		return
	}
	m.decisions.Add(ctx, n, metric.WithAttributes(
		attribute.String("kind", d.kind),
		attribute.String("action", string(d.action)),
		attribute.Bool("allowed", d.allowed)))
}

// reasonRevisionTimeout is the error counter's reason for a call denied
// because the revisions it asked for never arrived. It is a deny, not a
// failed call, but it has no validated kind to count a decision by.
const reasonRevisionTimeout = "revision_timeout"

// timedOut records a Check or CheckBatch call denied for a revision
// timeout.
func (m *metrics) timedOut(ctx context.Context) {
	m.countError(ctx, callerOf(ctx), reasonRevisionTimeout)
}

// failed records a Check or CheckBatch call that ended in err. Other
// procedures and a nil err record nothing.
func (m *metrics) failed(ctx context.Context, procedure string, caller identity.Caller, err error) {
	if err == nil {
		return
	}
	switch procedure {
	case latchkeyv1connect.AuthorizationServiceCheckProcedure, latchkeyv1connect.AuthorizationServiceCheckBatchProcedure:
		m.countError(ctx, caller, reasonOf(err).String())
	}
}

func (m *metrics) countError(ctx context.Context, caller identity.Caller, reason string) {
	if !m.checkErrors.Enabled(ctx) {
		return
	}
	name := callerOther
	switch {
	case caller.Subject == (engine.Subject{}):
		name = callerUnauthenticated
	case m.named[caller.Subject]:
		name = caller.Subject.ID
	}
	m.checkErrors.Add(ctx, 1, metric.WithAttributes(attribute.String("caller", name), attribute.String("reason", reason)))
}

// reasonOf is the code Connect answers err with. An error with a code keeps
// it. A handler returns a context's error bare, and Connect maps it on the
// way out.
func reasonOf(err error) connect.Code {
	var coded *connect.Error
	switch {
	case errors.As(err, &coded):
		return coded.Code()
	case errors.Is(err, context.Canceled):
		return connect.CodeCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return connect.CodeDeadlineExceeded
	}
	return connect.CodeOf(err)
}

// observeSnapshot reports the snapshot's age and size whenever metrics are
// collected, until the returned function is called. The age is that of the
// tenant confirmed least recently, the one closest to failing closed.
func (s *Server) observeSnapshot() (stop func()) {
	reg, err := s.metrics.meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		cur := s.snap.Current()
		oldest := s.snap.Confirmed("")
		for id := range cur.Tenants {
			if at := s.snap.Confirmed(id); at.Before(oldest) {
				oldest = at
			}
		}
		o.ObserveFloat64(s.metrics.snapshotAge, time.Since(oldest).Seconds())
		o.ObserveInt64(s.metrics.tenants, int64(len(cur.Tenants)))
		return nil
	}, s.metrics.snapshotAge, s.metrics.tenants)
	if err != nil {
		return func() {}
	}
	return func() { _ = reg.Unregister() }
}
