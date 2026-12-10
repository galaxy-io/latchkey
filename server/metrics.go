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

// metrics is the server's instruments, one for each metric catalog.go
// declares.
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
	m.checkDuration = m.histogram(checkDuration)
	m.decisions = m.counter(checkDecisions)
	m.checkErrors = m.counter(checkErrors)
	m.reloadDuration = m.histogram(reloadDuration)
	m.changes = m.counter(snapshotChanges)
	m.jitSubjects = m.counter(jitSubjects)
	// Errors leave a no-op instrument, here and below, and metrics never
	// fail a request.
	m.snapshotAge, _ = m.meter.Float64ObservableGauge(snapshotAge.name,
		metric.WithUnit(snapshotAge.unit), metric.WithDescription(snapshotAge.help))
	m.tenants, _ = m.meter.Int64ObservableGauge(snapshotTenants.name,
		metric.WithUnit(snapshotTenants.unit), metric.WithDescription(snapshotTenants.help))
	return m
}

func (m *metrics) counter(d desc) metric.Int64Counter {
	c, _ := m.meter.Int64Counter(d.name, metric.WithUnit(d.unit), metric.WithDescription(d.help))
	return c
}

func (m *metrics) histogram(d desc) metric.Float64Histogram {
	h, _ := m.meter.Float64Histogram(d.name, metric.WithUnit(d.unit), metric.WithDescription(d.help),
		metric.WithExplicitBucketBoundaries(d.buckets...))
	return h
}

// timeCheck records how long a Check or CheckBatch call that began at start
// took in its handler, whatever its outcome. A call refused before the
// handler is counted as an error and not timed. It is meant to be deferred.
func (m *metrics) timeCheck(ctx context.Context, start time.Time) {
	m.checkDuration.Record(ctx, time.Since(start).Seconds())
}

// reloaded records one snapshot load.
func (m *metrics) reloaded(scope string, took time.Duration) {
	m.reloadDuration.Record(context.Background(), took.Seconds(), metric.WithAttributes(attribute.String(attrScope, scope)))
}

// changed records that source found a change, if the snapshot is no longer
// before. A reload that something else ran in the meantime counts for
// source too, so a change can on rare occasions be counted twice.
func (s *Server) changed(ctx context.Context, before *engine.Snapshot, source string) {
	if s.snap.Current() != before {
		s.metrics.changes.Add(ctx, 1, metric.WithAttributes(attribute.String(attrSource, source)))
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
		attribute.String(attrKind, d.kind),
		attribute.String(attrAction, string(d.action)),
		attribute.Bool(attrAllowed, d.allowed)))
}

// timedOut records a Check or CheckBatch call denied for a revision
// timeout.
func (m *metrics) timedOut(ctx context.Context) {
	m.countError(ctx, callerOf(ctx), reasonRevisionTimeout)
}

// notProvisioned records a Check or CheckBatch call denied because its
// tenant is not provisioned.
func (m *metrics) notProvisioned(ctx context.Context) {
	m.countError(ctx, callerOf(ctx), reasonTenantNotProvisioned)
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
	m.checkErrors.Add(ctx, 1, metric.WithAttributes(attribute.String(attrCaller, name), attribute.String(attrReason, reason)))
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
