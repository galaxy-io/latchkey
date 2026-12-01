package otel

import (
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
)

// clearEnv unsets every variable FromEnv decides on, whatever the machine
// running the test has set.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, env := range []string{
		sdkDisabledEnv, endpointEnv, metricsEndpointEnv, protocolEnv, metricsProtocolEnv, metricsExporterEnv,
		"OTEL_SERVICE_NAME", "OTEL_RESOURCE_ATTRIBUTES",
	} {
		t.Setenv(env, "")
	}
}

func TestExports(t *testing.T) {
	for _, c := range []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"nothing set", nil, false},
		{"shared endpoint", map[string]string{endpointEnv: "http://collector:4317"}, true},
		{"metrics endpoint", map[string]string{metricsEndpointEnv: "http://collector:4317"}, true},
		{"exporter none", map[string]string{endpointEnv: "http://collector:4317", metricsExporterEnv: "none"}, false},
		{"sdk disabled", map[string]string{endpointEnv: "http://collector:4317", sdkDisabledEnv: "TRUE"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			clearEnv(t)
			for env, value := range c.env {
				t.Setenv(env, value)
			}
			if got := exports(); got != c.want {
				t.Errorf("exports() = %v, want %v", got, c.want)
			}
		})
	}
}

// With no endpoint FromEnv sets nothing and its shutdown does nothing.
func TestFromEnvWithNoEndpoint(t *testing.T) {
	clearEnv(t)
	shutdown, err := FromEnv(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// A protocol that is neither transport fails at start and names the
// variable it came from.
func TestFromEnvRefusesAnUnknownProtocol(t *testing.T) {
	clearEnv(t)
	t.Setenv(endpointEnv, "http://collector:4317")
	t.Setenv(metricsProtocolEnv, "carrier-pigeon")
	if _, err := FromEnv(t.Context()); err == nil || !strings.Contains(err.Error(), metricsProtocolEnv) {
		t.Fatalf("FromEnv = %v, want an error naming %s", err, metricsProtocolEnv)
	}
}

// The service is named latchkey unless the environment names it.
func TestResourceServiceName(t *testing.T) {
	name := func() string {
		v, _ := processResource(t.Context()).Set().Value(attribute.Key("service.name"))
		return v.AsString()
	}
	clearEnv(t)
	if got := name(); got != serviceName {
		t.Errorf("service.name = %q, want %q", got, serviceName)
	}
	t.Setenv("OTEL_SERVICE_NAME", "authz")
	if got := name(); got != "authz" {
		t.Errorf("service.name = %q with OTEL_SERVICE_NAME set, want authz", got)
	}
}
