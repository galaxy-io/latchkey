package latchkey

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// instrumentation is the name the SDK's spans and metrics carry.
const instrumentation = "github.com/galaxy-io/latchkey"

// telemetry is the SDK's spans and metrics, from the global OpenTelemetry
// providers, so a product that sets none pays nothing.
type telemetry struct {
	tracer        trace.Tracer
	checkDuration metric.Float64Histogram
	checkTimeouts metric.Int64Counter
	unavailable   metric.Int64Counter
	cacheLookups  metric.Int64Counter
	pushFailures  metric.Int64Counter
}

// tel is created once, on first use. The global providers delegate, so a
// provider the product sets later still receives everything.
var tel = sync.OnceValue(func() *telemetry {
	m := otel.Meter(instrumentation)
	t := &telemetry{tracer: otel.Tracer(instrumentation)}
	// Errors leave a no-op instrument, and telemetry never fails a request.
	t.checkDuration, _ = m.Float64Histogram("latchkey.sdk.check.duration",
		metric.WithUnit("s"), metric.WithDescription("Time a CheckBatch call took"))
	t.checkTimeouts, _ = m.Int64Counter("latchkey.sdk.check.timeouts",
		metric.WithDescription("CheckBatch calls that ran out of time"))
	t.unavailable, _ = m.Int64Counter("latchkey.sdk.check.unavailable",
		metric.WithDescription("Requests denied because Latchkey could not be asked"))
	t.cacheLookups, _ = m.Int64Counter("latchkey.sdk.cache.lookups",
		metric.WithDescription("Decision cache lookups, by hit"))
	t.pushFailures, _ = m.Int64Counter("latchkey.sdk.registration.failures",
		metric.WithDescription("Failed RegisterDomain pushes"))
	return t
})

// span starts a span named latchkey.<name>.
func (t *telemetry) span(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return t.tracer.Start(ctx, "latchkey."+name, trace.WithAttributes(attrs...))
}
