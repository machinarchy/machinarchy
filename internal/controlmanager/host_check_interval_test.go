package controlmanager

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const week = 7 * 24 * time.Hour

type intervalHosts struct {
	resource.HostRepository
	host   *resource.Host
	marked []string
}

func (h *intervalHosts) GetHost(context.Context, int, resource.ID) (*resource.Host, error) {
	copied := *h.host
	return &copied, nil
}

func (h *intervalHosts) ObserveHost(context.Context, int, resource.ID, uint64, resource.HostPhase, []resource.Condition, []resource.ObservedHostKey, time.Time) error {
	return nil
}

func (h *intervalHosts) MarkHostProbe(_ context.Context, _ int, _ resource.ID, _ uint64, reason string, _ time.Time) error {
	h.marked = append(h.marked, reason)
	return nil
}

type recordingProber struct {
	requests []resource.ProbeRequest
	refuse   bool
}

func (p *recordingProber) RequestProbe(request resource.ProbeRequest) bool {
	if p.refuse {
		return false
	}
	p.requests = append(p.requests, request)
	return true
}

func intervalFixture(t *testing.T, reason string, checkedAgo time.Duration) (*HostController, *intervalHosts, *recordingProber, ResourceKey) {
	t.Helper()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	checked := now.Add(-checkedAgo)
	id, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	hosts := &intervalHosts{host: &resource.Host{
		Metadata: resource.HostMetadata{ID: id, WorkspaceID: 1, Generation: 2},
		Status: resource.HostStatus{ObservedGeneration: 2, LastObservedAt: &checked,
			Conditions: []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: reason, LastTransitionTime: checked}}},
	}}
	prober := &recordingProber{}
	controller, err := NewHostController(hosts, prober)
	if err != nil {
		t.Fatal(err)
	}
	controller.now = func() time.Time { return now }
	controller.SetSSHCheckInterval(week)
	return controller, hosts, prober, ResourceKey{Kind: HostResourceKind, WorkspaceID: 1, ID: string(id)}
}

func step(t *testing.T, controller *HostController, key ResourceKey) ReconcileResult {
	t.Helper()
	result, err := controller.Reconcile(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestAReadySSHHostWaitsForItsInterval(t *testing.T) {
	controller, hosts, prober, key := intervalFixture(t, resource.ReasonSSHVerified, 6*24*time.Hour)
	for range 3 { // resyncs, and the same stored time after a restart
		result := step(t, controller, key)
		if result.RequeueAfter < 24*time.Hour || result.RequeueAfter > 24*time.Hour+week/sshCheckJitterDivisor {
			t.Fatalf("requeue after %v", result.RequeueAfter)
		}
	}
	if len(prober.requests) != 0 || len(hosts.marked) != 0 {
		t.Fatalf("a waiting Host was probed or marked: %v %v", prober.requests, hosts.marked)
	}
}

func TestADueSSHHostIsProbedAndOverdueFollowsTheInterval(t *testing.T) {
	controller, hosts, prober, key := intervalFixture(t, resource.ReasonSSHVerified, week+week/sshCheckJitterDivisor)
	controller.SetProbeStaleness(24 * time.Hour)
	step(t, controller, key)
	if len(prober.requests) != 1 || prober.requests[0].Urgent {
		t.Fatalf("requests = %+v", prober.requests)
	}
	if len(hosts.marked) != 0 {
		t.Fatalf("a Host just due was marked %v", hosts.marked)
	}
	old := hosts.host.Status.LastObservedAt.Add(-24 * time.Hour)
	hosts.host.Status.LastObservedAt = &old
	step(t, controller, key)
	if len(hosts.marked) != 1 || hosts.marked[0] != resource.ReasonProbeOverdue {
		t.Fatalf("marked = %v", hosts.marked)
	}
}

func TestChecksThatDoNotWaitForTheInterval(t *testing.T) {
	for name, change := range map[string]func(*resource.Host){
		"new generation": func(h *resource.Host) { h.Metadata.Generation++ },
		"never checked":  func(h *resource.Host) { h.Status.LastObservedAt = nil },
		"agent host":     func(h *resource.Host) { h.Status.Conditions[0].Reason = "AgentConnected" },
		"not ready":      func(h *resource.Host) { h.Status.Conditions[0].Status = resource.ConditionFalse },
	} {
		t.Run(name, func(t *testing.T) {
			controller, hosts, prober, key := intervalFixture(t, resource.ReasonSSHVerified, time.Minute)
			change(hosts.host)
			step(t, controller, key)
			if len(prober.requests) != 1 {
				t.Fatalf("requests = %+v", prober.requests)
			}
		})
	}
}

// A host-key failure on a run or a changed Access Profile arrives as an event.
func TestAnEventChecksAReadyHostAtOnce(t *testing.T) {
	controller, hosts, prober, key := intervalFixture(t, resource.ReasonSSHVerified, time.Minute)
	controller.Requested(key)
	prober.refuse = true
	if result := step(t, controller, key); result.RequeueAfter != probeRefusedRetry {
		t.Fatalf("requeue after %v", result.RequeueAfter)
	}
	prober.refuse = false
	step(t, controller, key)
	if len(prober.requests) != 1 || !prober.requests[0].Urgent {
		t.Fatalf("requests = %+v", prober.requests)
	}
	// A check that reports nothing is asked for again.
	step(t, controller, key)
	if len(prober.requests) != 2 {
		t.Fatalf("an unreported check was dropped: %+v", prober.requests)
	}
	observation := resource.HostObservation{Conditions: hosts.host.Status.Conditions}
	if err := controller.ProbeFinished(context.Background(), hosts.host, observation); err != nil {
		t.Fatal(err)
	}
	step(t, controller, key)
	if len(prober.requests) != 2 {
		t.Fatalf("checked again after the result: %+v", prober.requests)
	}
}

func TestChecksOfHostsLastCheckedTogetherSpreadOut(t *testing.T) {
	controller, hosts, _, _ := intervalFixture(t, resource.ReasonSSHVerified, 0)
	seen := map[time.Time]bool{}
	for range 50 {
		id, err := resource.NewResourceID()
		if err != nil {
			t.Fatal(err)
		}
		hosts.host.Metadata.ID = id
		due, periodic := controller.nextCheck(hosts.host)
		earliest := hosts.host.Status.LastObservedAt.Add(week)
		if !periodic || due.Before(earliest) || due.After(earliest.Add(week/sshCheckJitterDivisor)) {
			t.Fatalf("due = %v, periodic = %v", due, periodic)
		}
		seen[due] = true
	}
	if len(seen) < 40 {
		t.Fatalf("only %d distinct due times of 50", len(seen))
	}
}
