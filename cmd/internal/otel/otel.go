// Package otel sends the process's metrics over OTLP when an endpoint is
// configured, and nowhere otherwise.
package otel

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"

	"github.com/galaxy-io/latchkey/version"
)

const (
	serviceName = "latchkey"

	sdkDisabledEnv     = "OTEL_SDK_DISABLED"
	endpointEnv        = "OTEL_EXPORTER_OTLP_ENDPOINT"
	metricsEndpointEnv = "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"
	protocolEnv        = "OTEL_EXPORTER_OTLP_PROTOCOL"
	metricsProtocolEnv = "OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"
	metricsExporterEnv = "OTEL_METRICS_EXPORTER"

	exporterNone = "none"
	protocolGRPC = "grpc"
	protocolHTTP = "http/protobuf"
)

// FromEnv sets the global meter provider from the standard OTEL_* variables
// and returns what flushes and stops it, to call on exit. Metrics export
// over OTLP when OTEL_EXPORTER_OTLP_ENDPOINT or
// OTEL_EXPORTER_OTLP_METRICS_ENDPOINT is set, unless OTEL_METRICS_EXPORTER
// is none or OTEL_SDK_DISABLED is true. Otherwise nothing is set and
// metrics cost nothing. The transport is
// OTEL_EXPORTER_OTLP_METRICS_PROTOCOL, else OTEL_EXPORTER_OTLP_PROTOCOL,
// else gRPC. The exporter and resource read the other standard variables
// (headers, timeout, compression, service name, resource attributes).
// Export errors are logged at warn level.
func FromEnv(ctx context.Context) (shutdown func(context.Context) error, err error) {
	if !exports() {
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := metricExporter(ctx)
	if err != nil {
		return nil, err
	}
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		slog.Warn("opentelemetry error", "error", err)
	}))
	provider := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(processResource(ctx)),
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter)),
	)
	otel.SetMeterProvider(provider)
	return provider.Shutdown, nil
}

// exports reports whether metrics are sent: an endpoint is set and nothing
// turns them off.
func exports() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv(sdkDisabledEnv)), "true") {
		return false
	}
	if os.Getenv(metricsExporterEnv) == exporterNone {
		return false
	}
	return os.Getenv(endpointEnv) != "" || os.Getenv(metricsEndpointEnv) != ""
}

func metricExporter(ctx context.Context) (sdkmetric.Exporter, error) {
	env, value := metricsProtocolEnv, os.Getenv(metricsProtocolEnv)
	if value == "" {
		env, value = protocolEnv, os.Getenv(protocolEnv)
	}
	var exporter sdkmetric.Exporter
	var err error
	switch value {
	case "", protocolGRPC:
		exporter, err = otlpmetricgrpc.New(ctx)
	case protocolHTTP:
		exporter, err = otlpmetrichttp.New(ctx)
	default:
		return nil, fmt.Errorf("otel: unknown %s %q (%s, %s)", env, value, protocolGRPC, protocolHTTP)
	}
	if err != nil {
		return nil, fmt.Errorf("otel: metric exporter: %w", err)
	}
	return exporter, nil
}

// processResource names the service latchkey at the build's version, and
// the instance after the hostname, so replicas export separate series. OTEL_SERVICE_NAME and
// OTEL_RESOURCE_ATTRIBUTES win over both.
func processResource(ctx context.Context) *resource.Resource {
	attrs := []resource.Option{
		resource.WithTelemetrySDK(),
		resource.WithAttributes(semconv.ServiceName(serviceName), semconv.ServiceVersion(version.Version)),
	}
	if hostname, err := os.Hostname(); err == nil {
		attrs = append(attrs, resource.WithAttributes(semconv.ServiceInstanceID(hostname)))
	}
	// On error the resource still holds whatever could be read.
	res, err := resource.New(ctx, append(attrs, resource.WithFromEnv())...)
	if err != nil {
		slog.WarnContext(ctx, "opentelemetry resource is incomplete", "error", err)
	}
	return res
}
