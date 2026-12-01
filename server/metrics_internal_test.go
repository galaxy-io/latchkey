package server

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
)

// changesBy collects the snapshot change counter by source, and reports
// whether the snapshot gauges were collected with it.
func changesBy(t *testing.T, reader *sdkmetric.ManualReader) (bySource map[string]int64, gauges bool) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	bySource = map[string]int64{}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			switch m.Name {
			case "latchkey.server.snapshot.changes":
				for _, p := range m.Data.(metricdata.Sum[int64]).DataPoints {
					source, _ := p.Attributes.Value("source")
					bySource[source.AsString()] = p.Value
				}
			case "latchkey.server.snapshot.age", "latchkey.server.snapshot.tenants":
				gauges = true
			}
		}
	}
	return bySource, gauges
}

// A change is counted by what found it, and only when the snapshot moved:
// a notification already held or forged counts nothing.
func TestSnapshotChangesAreCountedBySource(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	_, n, change, _ := listening(t, WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))))
	want := map[string]int64{}
	expect := func(after string) {
		t.Helper()
		got, _ := changesBy(t, reader)
		if len(got) != len(want) || got[sourceNotify] != want[sourceNotify] || got[sourceResync] != want[sourceResync] || got[sourcePoll] != want[sourcePoll] {
			t.Fatalf("after %s the changes are %v, want %v", after, got, want)
		}
	}

	change(datastore.Notification{Resync: true})
	expect("a resync that found nothing")

	rev := addGroup(t, n, "acme", "ops")
	change(datastore.Notification{Tenant: "acme", Revision: rev})
	want[sourceNotify] = 1
	expect("a notified change")

	change(datastore.Notification{Tenant: "acme", Revision: rev})
	change(datastore.Notification{Tenant: "acme", Revision: 1 << 40})
	expect("a repeated and a forged notification")

	addGroup(t, n, "acme", "dev")
	change(datastore.Notification{Resync: true})
	want[sourceResync] = 1
	expect("a resync that found a change")
}

// A poll that finds a change counts it, and the polls after it, which
// find none, count nothing.
func TestPollCountsWhatItFinds(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureTenant(t.Context(), "acme", nil, tester); err != nil {
		t.Fatal(err)
	}
	reader := sdkmetric.NewManualReader()
	s, err := New(t.Context(), store, noCallers{}, Authority{}, WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))))
	if err != nil {
		t.Fatal(err)
	}
	s.pollInterval = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	if _, err := store.WriteTenant(t.Context(), "acme", tester, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(t.Context(), "ops")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got, _ := changesBy(t, reader); got[sourcePoll] == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the poll never counted the change it found")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got, _ := changesBy(t, reader); len(got) != 1 || got[sourcePoll] != 1 {
		t.Fatalf("after ten more polls the changes are %v, want only the one poll", got)
	}
}

// The snapshot gauges are reported only while Run runs, so a stopped
// server leaves nothing registered with the meter.
func TestSnapshotGaugesEndWithRun(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	_, _, _, stop := listening(t, WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))))
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, gauges := changesBy(t, reader); gauges {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the snapshot gauges were never reported while Run ran")
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	if _, gauges := changesBy(t, reader); gauges {
		t.Fatal("the snapshot gauges are still reported after Run returned")
	}
}

// The age reported is the oldest tenant's. One tenant that cannot be
// reloaded ages while the kinds and the other tenant stay confirmed.
func TestSnapshotAgeIsTheOldestTenants(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"acme", "globex"} {
		if _, _, err := store.EnsureTenant(t.Context(), id, nil, tester); err != nil {
			t.Fatal(err)
		}
	}
	broken := &brokenTenant{Store: store, tenant: "acme"}
	reader := sdkmetric.NewManualReader()
	s, err := New(t.Context(), broken, noCallers{}, Authority{}, WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))))
	if err != nil {
		t.Fatal(err)
	}
	s.pollInterval = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	broken.fail.Store(true)
	if _, err := store.WriteTenant(t.Context(), "acme", tester, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(t.Context(), "ops")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "latchkey.server.snapshot.age" {
				continue
			}
			if age := m.Data.(metricdata.Gauge[float64]).DataPoints[0].Value; age < 0.25 {
				t.Fatalf("snapshot.age = %vs with one tenant unconfirmed for 300ms, want its age", age)
			}
			return
		}
	}
	t.Fatal("snapshot.age was not reported")
}
