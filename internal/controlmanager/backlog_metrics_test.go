package controlmanager

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type fakeBacklog struct {
	backlog resource.Backlog
	err     error
	reads   int
}

func (f *fakeBacklog) Backlog(context.Context) (resource.Backlog, error) {
	f.reads++
	return f.backlog, f.err
}

func TestBacklogCollectorReadsSeldomAndAgesGrow(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	source := &fakeBacklog{backlog: resource.Backlog{OldestQueued: now.Add(-time.Minute)}}
	c := NewBacklogCollector(source, slog.New(slog.DiscardHandler))
	c.now = func() time.Time { return now }
	check := func(want float64) {
		t.Helper()
		if got := gathered(t, c)["machinarchy_oldest_queued_run_age_seconds"]; got != want {
			t.Fatalf("age = %v, want %v", got, want)
		}
	}
	check(60)
	now = now.Add(5 * time.Second)
	check(65)
	if source.reads != 1 {
		t.Fatalf("reads = %d, want 1", source.reads)
	}
	now = now.Add(backlogMaxAge)
	check(75)
	if source.reads != 2 {
		t.Fatalf("reads = %d, want 2", source.reads)
	}
}

// A failed read must not look like nothing waiting.
func TestBacklogCollectorFailedReadReportsNoCounts(t *testing.T) {
	c := NewBacklogCollector(&fakeBacklog{err: errors.New("down")}, slog.New(slog.DiscardHandler))
	got := gathered(t, c)
	if len(got) != 1 || got["machinarchy_backlog_collection_success"] != 0 {
		t.Fatalf("metrics after a failed read: %v", got)
	}
}

// gathered returns the value of each unlabelled gauge of c.
func gathered(t *testing.T, c prometheus.Collector) map[string]float64 {
	t.Helper()
	registry := prometheus.NewPedanticRegistry()
	registry.MustRegister(c)
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]float64{}
	for _, family := range families {
		values[family.GetName()] = family.GetMetric()[0].GetGauge().GetValue()
	}
	return values
}

func TestHostCountStateFollowsTheWebUI(t *testing.T) {
	for _, tc := range []struct {
		phase  resource.HostPhase
		status resource.ConditionStatus
		reason string
		want   string
	}{
		{resource.HostActive, "", "", resource.HostCountChecking},
		{resource.HostActive, resource.ConditionTrue, "Connected", resource.HostCountHealthy},
		{resource.HostPending, resource.ConditionFalse, "HostKeyPendingApproval", resource.HostCountKeyCheck},
		{resource.HostActive, resource.ConditionFalse, "HostKeyChanged", resource.HostCountKeyChanged},
		{resource.HostPending, resource.ConditionFalse, "ConnectionRefused", resource.HostCountChecking},
		{resource.HostActive, resource.ConditionFalse, "ConnectionRefused", resource.HostCountUnreachable},
		{resource.HostActive, resource.ConditionFalse, "AuthenticationFailed", resource.HostCountAttention},
	} {
		if got := resource.HostCountState(tc.phase, tc.status, tc.reason); got != tc.want {
			t.Errorf("HostCountState(%s, %s, %s) = %s, want %s", tc.phase, tc.status, tc.reason, got, tc.want)
		}
	}
}
