package dispatch_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/dispatch"
	"github.com/machinarchy/machinarchy/internal/dispatch/probe"
	"github.com/machinarchy/machinarchy/internal/dispatch/slots"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
)

// readyChecker answers every probe with a ready Host. Hosts named in block
// hang until the probe is cut off.
type readyChecker struct{ block string }

func (c readyChecker) ReconcileHost(ctx context.Context, host *resource.Host) (resource.HostObservation, error) {
	if c.block != "" && host.Metadata.Name == c.block {
		<-ctx.Done()
		return resource.HostObservation{}, ctx.Err()
	}
	return resource.HostObservation{Phase: resource.HostActive, Conditions: []resource.Condition{
		{Type: "Ready", Status: resource.ConditionTrue, Reason: "SSHVerified"},
		{Type: "Reachable", Status: resource.ConditionTrue, Reason: "Reachable"},
	}}, nil
}

type hostLoop struct {
	controller *controlmanager.HostController
	prober     *probe.Prober
}

func newHostLoop(t *testing.T, e *env, checker probe.Checker, probeSlots int, metrics *slots.Metrics) hostLoop {
	t.Helper()
	prober, err := probe.New(probe.Dependencies{Hosts: e.stores.ResourceHosts, Checker: checker, Slots: probeSlots, Metrics: metrics})
	if err != nil {
		t.Fatal(err)
	}
	controller, err := controlmanager.NewHostController(e.stores.ResourceHosts, prober)
	if err != nil {
		t.Fatal(err)
	}
	prober.SetSink(controller)
	return hostLoop{controller: controller, prober: prober}
}

func start(t *testing.T, run func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func (e *env) newHost(name string) *resource.Host {
	e.t.Helper()
	host, err := resource.NewHost(1, 0, name, nil, resource.HostSpec{AccessProfileID: e.profile.ID,
		AccessTarget: resource.HostAccessTarget{Endpoint: name + ":22"}}, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.stores.ResourceHosts.CreateHost(context.Background(), host); err != nil {
		e.t.Fatal(err)
	}
	return host
}

func (e *env) host(id resource.ID) *resource.Host {
	e.t.Helper()
	host, err := e.stores.ResourceHosts.GetHost(context.Background(), 1, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return host
}

func ready(host *resource.Host) resource.Condition {
	condition, _ := resource.ReadyCondition(host.Status.Conditions)
	return condition
}

func operationFor(t *testing.T, task string) *resource.Operation {
	t.Helper()
	id, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	return &resource.Operation{ID: id, WorkspaceID: 1, Spec: resource.OperationSpec{Task: resource.TaskSpec{Name: task}}}
}

func newDispatcher(t *testing.T, e *env, runSlots int, metrics *slots.Metrics) *dispatch.Dispatcher {
	t.Helper()
	d, err := dispatch.New(dispatch.Dependencies{Operations: e.stores.Operations, Hosts: e.stores.ResourceHosts,
		Profiles: e.stores.ResourceProfiles, Connector: scriptedConnector{}, Executor: executortest.Scripted{Program: scriptedConnector{}}, ExecutionPolicy: func() domain.ExecutionPolicy { return e.policy },
		Slots: metrics, PlanSlots: 1}, runSlots)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// ADR-074 §2, §4: a full class takes no slot of another, and a new Host is
// probed to Ready within 5 seconds while the run class is flooded.
func TestAFullClassStarvesNoOther(t *testing.T) {
	e := newEnv(t)
	registry := prometheus.NewRegistry()
	metrics := slots.NewMetrics(registry)
	d := newDispatcher(t, e, 2, metrics)

	var held []resource.DispatchSlot
	reserve := func(task string) bool {
		slot, ok := d.Reserve(operationFor(t, task))
		if ok {
			held = append(held, slot)
		}
		return ok
	}
	// Flood runs: the plan class stays free.
	if first, second := reserve("exec.run"), reserve("exec.run"); !first || !second {
		t.Fatal("run slots not granted")
	}
	for range 20 {
		if reserve("exec.run") {
			t.Fatal("a run beyond the class limit got a slot")
		}
	}
	if !reserve("config.apply") {
		t.Fatal("runs starved the plan class")
	}
	if reserve("config.observe") {
		t.Fatal("a plan beyond the class limit got a slot")
	}

	loop := newHostLoop(t, e, readyChecker{}, 1, metrics)
	start(t, loop.prober.Start)
	host := e.newHost("web-1")
	began := time.Now()
	if _, err := loop.controller.Reconcile(context.Background(), hostKey(host)); err != nil {
		t.Fatal(err)
	}
	for ready(e.host(host.Metadata.ID)).Status != resource.ConditionTrue {
		if time.Since(began) > 5*time.Second {
			t.Fatalf("Host not Ready while runs are flooded: %+v", e.host(host.Metadata.ID).Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, slot := range held {
		slot.Release()
	}
	// Full plans take no run slot.
	held = nil
	if !reserve("config.apply") || !reserve("exec.run") {
		t.Fatal("a full plan class starved runs")
	}
	for _, slot := range held {
		slot.Release()
	}
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	refused := map[string]float64{}
	for _, family := range families {
		if family.GetName() != "machinarchy_dispatch_refused_total" {
			continue
		}
		for _, m := range family.GetMetric() {
			refused[m.GetLabel()[0].GetValue()] = m.GetCounter().GetValue()
		}
	}
	if refused["run"] != 20 || refused["plan"] != 1 || refused["probe"] != 0 {
		t.Fatalf("refused = %v", refused)
	}
}

// A probe class that hangs takes nothing from runs.
func TestStuckProbesStarveNoRun(t *testing.T) {
	e := newEnv(t)
	loop := newHostLoop(t, e, readyChecker{block: "stuck"}, 1, nil)
	start(t, loop.prober.Start)
	host := e.newHost("stuck")
	if _, err := loop.controller.Reconcile(context.Background(), hostKey(host)); err != nil {
		t.Fatal(err)
	}
	d := newDispatcher(t, e, 1, nil)
	slot, ok := d.Reserve(operationFor(t, "exec.run"))
	if !ok {
		t.Fatal("no run slot while probes hang")
	}
	slot.Release()
}

func hostKey(host *resource.Host) controlmanager.ResourceKey {
	return controlmanager.ResourceKey{Kind: controlmanager.HostResourceKind, WorkspaceID: 1, ID: string(host.Metadata.ID)}
}

// ADR-074 §4: a result for an earlier generation is dropped.
func TestAnOldGenerationProbeResultIsDropped(t *testing.T) {
	e := newEnv(t)
	loop := newHostLoop(t, e, readyChecker{}, 1, nil)
	host := e.newHost("web-1")
	before := e.host(host.Metadata.ID)
	next := before.Spec
	next.AccessTarget.Endpoint = "other:22"
	if err := e.stores.ResourceHosts.UpdateHostSpec(context.Background(), resource.UpdateHostSpecCommand{
		WorkspaceID:        1,
		ID:                 host.Metadata.ID,
		ExpectedRevision:   before.Metadata.Revision,
		ExpectedGeneration: before.Metadata.Generation,
		Spec:               next,
		Now:                time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	observation, err := readyChecker{}.ReconcileHost(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	if err := loop.controller.ProbeFinished(context.Background(), before, observation); err != nil {
		t.Fatal(err)
	}
	after := e.host(host.Metadata.ID)
	if got := ready(after); got.Status != resource.ConditionUnknown || got.Reason != resource.ReasonProbePending || after.Status.ObservedGeneration != 0 {
		t.Fatalf("old result was stored: %+v", after.Status)
	}
}

// ADR-074 §4: with no probes running, a pending or stale result becomes
// ProbeOverdue after the bound, and a later result replaces it.
func TestAStoppedProbeClassLeadsToProbeOverdue(t *testing.T) {
	e := newEnv(t)
	loop := newHostLoop(t, e, readyChecker{}, 1, nil)
	loop.controller.SetProbeStaleness(200 * time.Millisecond)
	ctx := context.Background()
	observed, pending := e.newHost("observed"), e.newHost("pending")
	result, err := readyChecker{}.ReconcileHost(ctx, observed)
	if err != nil {
		t.Fatal(err)
	}
	if err := loop.controller.ProbeFinished(ctx, e.host(observed.Metadata.ID), result); err != nil {
		t.Fatal(err)
	}
	// Before the bound the last result stands.
	if _, err := loop.controller.Reconcile(ctx, hostKey(observed)); err != nil {
		t.Fatal(err)
	}
	if got := ready(e.host(observed.Metadata.ID)); got.Status != resource.ConditionTrue {
		t.Fatalf("a periodic re-check dropped the last result: %+v", got)
	}
	time.Sleep(300 * time.Millisecond)
	for _, host := range []*resource.Host{observed, pending} {
		if _, err := loop.controller.Reconcile(ctx, hostKey(host)); err != nil {
			t.Fatal(err)
		}
		if got := ready(e.host(host.Metadata.ID)); got.Status != resource.ConditionUnknown || got.Reason != resource.ReasonProbeOverdue {
			t.Fatalf("%s: Ready = %+v, want ProbeOverdue", host.Metadata.Name, got)
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	loop.controller.SetWake(func(controlmanager.ResourceKey) { wg.Done() })
	start(t, loop.prober.Start) // the queued requests now run
	wg.Wait()
	for _, host := range []*resource.Host{observed, pending} {
		if got := ready(e.host(host.Metadata.ID)); got.Status != resource.ConditionTrue {
			t.Fatalf("%s did not recover: %+v", host.Metadata.Name, got)
		}
	}
}
