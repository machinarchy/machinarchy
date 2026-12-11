package controlmanager

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// driftFleet is an in-memory set of assignments with the history that decides
// which are due, as the store does.
type driftFleet struct {
	assignments map[domain.WorkspaceID][]resource.ConfigAssignment // by workspace, in ID order
	lastCheck   map[resource.ID]time.Time
	running     map[resource.ID]bool // a plan of it is still running
	fail        map[resource.ID]error
	checked     []resource.ID
	actors      []domain.AuditActor
	cutoffs     []time.Time
	event       map[resource.ID]bool // something happened since its latest check
	triggered   []resource.ID
}

func newDriftFleet() *driftFleet {
	return &driftFleet{assignments: map[domain.WorkspaceID][]resource.ConfigAssignment{}, lastCheck: map[resource.ID]time.Time{},
		running: map[resource.ID]bool{}, fail: map[resource.ID]error{}, event: map[resource.ID]bool{}}
}

func (f *driftFleet) add(workspace domain.WorkspaceID, n int) {
	for range n {
		id := resource.ID(fmt.Sprintf("00000000-0000-4000-8000-%012d", len(f.assignments[workspace])+1+int(workspace)*1000))
		f.assignments[workspace] = append(f.assignments[workspace], resource.ConfigAssignment{ID: id, WorkspaceID: workspace,
			ConfigAssignmentSpec: resource.ConfigAssignmentSpec{Mode: resource.ModeDetect}})
	}
}

func (f *driftFleet) ListConfigWorkspaces(_ context.Context, after domain.WorkspaceID, limit int) ([]domain.WorkspaceID, error) {
	var ids []domain.WorkspaceID
	for workspace := range f.assignments {
		if workspace > after {
			ids = append(ids, workspace)
		}
	}
	slices.Sort(ids)
	return ids[:min(limit, len(ids))], nil
}

func (f *driftFleet) ListConfigAssignmentsDueForCheck(ctx context.Context, workspace domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.cutoffs = append(f.cutoffs, cutoff)
	var due []resource.ConfigAssignment
	for _, assignment := range f.assignments[workspace] {
		if assignment.ID > after && len(due) < limit && !f.lastCheck[assignment.ID].After(cutoff) {
			due = append(due, assignment)
		}
	}
	return due, nil
}

func (f *driftFleet) CheckConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigReconciliation, error) {
	actor, _ := domain.AuditActorFrom(ctx)
	f.actors = append(f.actors, actor)
	if err := f.fail[assignment.ID]; err != nil {
		return nil, err
	}
	if f.running[assignment.ID] {
		return nil, nil
	}
	f.lastCheck[assignment.ID] = now
	f.checked = append(f.checked, assignment.ID)
	return &resource.ConfigReconciliation{AssignmentID: assignment.ID, Outcome: resource.ReconcileObserving, PlanID: "plan"}, nil
}

func (f *driftFleet) ListConfigAssignmentsWithEvents(_ context.Context, workspace domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error) {
	var found []resource.ConfigAssignment
	for _, assignment := range f.assignments[workspace] {
		last, checked := f.lastCheck[assignment.ID]
		if assignment.ID > after && len(found) < limit && checked && !last.After(cutoff) && f.event[assignment.ID] {
			found = append(found, assignment)
		}
	}
	return found, nil
}

func (f *driftFleet) CheckTriggeredConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigReconciliation, error) {
	entry, err := f.CheckConfigAssignment(ctx, assignment, now)
	if entry != nil {
		f.event[assignment.ID] = false
		f.triggered = append(f.triggered, assignment.ID)
	}
	return entry, err
}

func counterValue(t *testing.T, counter prometheus.Metric) float64 {
	t.Helper()
	var metric dto.Metric
	if err := counter.Write(&metric); err != nil {
		t.Fatal(err)
	}
	return metric.GetCounter().GetValue()
}

func newTestDriftChecker(t *testing.T, f *driftFleet, now *time.Time) *DriftChecker {
	t.Helper()
	registry := prometheus.NewRegistry()
	checker, err := NewDriftChecker(DriftCheckerDependencies{Due: f, Checker: f, Registerer: registry}, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	checker.now = func() time.Time { return *now }
	return checker
}

func TestNewDriftCheckerRefusesWhatCannotRun(t *testing.T) {
	f := newDriftFleet()
	for name, test := range map[string]struct {
		deps     DriftCheckerDependencies
		interval time.Duration
	}{
		"no due":     {DriftCheckerDependencies{Checker: f}, time.Hour},
		"no checker": {DriftCheckerDependencies{Due: f}, time.Hour},
		"too short":  {DriftCheckerDependencies{Due: f, Checker: f}, MinDriftCheckInterval - time.Second},
		"zero":       {DriftCheckerDependencies{Due: f, Checker: f}, 0},
		"a negative": {DriftCheckerDependencies{Due: f, Checker: f}, -time.Hour},
	} {
		if _, err := NewDriftChecker(test.deps, test.interval); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestDriftCheckerListsWorkspacesWithAssignments(t *testing.T) {
	f := newDriftFleet()
	f.add(4, 1)
	f.add(2, 1)
	now := time.Now()
	checker := newTestDriftChecker(t, f, &now)
	keys, err := checker.List(context.Background(), ResourceKey{}, 10)
	if err != nil || len(keys) != 2 || keys[0].WorkspaceID != 2 || keys[1].WorkspaceID != 4 || keys[0].Kind != checker.Kind() {
		t.Fatalf("keys = %+v, %v", keys, err)
	}
	if keys, err := checker.List(context.Background(), keys[0], 10); err != nil || len(keys) != 1 || keys[0].WorkspaceID != 4 {
		t.Fatalf("keys after the first = %+v, %v", keys, err)
	}
}

// A check is made once per interval: not again before it, and again after it.
func TestDriftCheckerChecksOncePerInterval(t *testing.T) {
	f := newDriftFleet()
	f.add(1, 3)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	checker := newTestDriftChecker(t, f, &now)
	key := ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}
	reconcile := func() {
		t.Helper()
		result, err := checker.Reconcile(context.Background(), key)
		if err != nil || result.RequeueAfter != driftCadence {
			t.Fatalf("reconcile = %+v, %v", result, err)
		}
	}

	reconcile()
	if len(f.checked) != 3 {
		t.Fatalf("first step checked %d assignments", len(f.checked))
	}
	if got := f.cutoffs[0]; !got.Equal(now.Add(-15 * time.Minute)) {
		t.Fatalf("cutoff = %s, want one interval before now", got)
	}
	for _, actor := range f.actors {
		if actor.Source != DriftAuditSource || actor.UserID != 0 {
			t.Fatalf("a check is audited as %+v", actor)
		}
	}
	now = now.Add(14 * time.Minute)
	reconcile()
	if len(f.checked) != 3 {
		t.Fatalf("checked again inside the interval: %d", len(f.checked))
	}
	now = now.Add(2 * time.Minute)
	reconcile()
	if len(f.checked) != 6 {
		t.Fatalf("checked %d after the interval, want 6", len(f.checked))
	}
	if got := counterValue(t, checker.checks.WithLabelValues(resource.ReconcileObserving)); got != 6 {
		t.Fatalf("observing checks counted = %v", got)
	}
}

// One step makes at most driftChecksPerStep checks; the rest follow.
func TestDriftCheckerBoundsAStep(t *testing.T) {
	f := newDriftFleet()
	f.add(1, driftChecksPerStep+5)
	now := time.Now()
	checker := newTestDriftChecker(t, f, &now)
	key := ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}
	if _, err := checker.Reconcile(context.Background(), key); err != nil || len(f.checked) != driftChecksPerStep {
		t.Fatalf("first step checked %d, %v; want %d", len(f.checked), err, driftChecksPerStep)
	}
	if _, err := checker.Reconcile(context.Background(), key); err != nil || len(f.checked) != driftChecksPerStep+5 {
		t.Fatalf("second step left %d checked, %v; want %d", len(f.checked), err, driftChecksPerStep+5)
	}
}

// Assignments whose plan still runs are skipped and do not use the budget of
// the ones behind them.
func TestDriftCheckerSkipsRunningPlansWithoutStarvingTheRest(t *testing.T) {
	f := newDriftFleet()
	f.add(1, driftChecksPerStep+3)
	for _, assignment := range f.assignments[1][:driftChecksPerStep] {
		f.running[assignment.ID] = true
	}
	now := time.Now()
	checker := newTestDriftChecker(t, f, &now)
	key := ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}
	if _, err := checker.Reconcile(context.Background(), key); err != nil || len(f.checked) != 3 {
		t.Fatalf("checked %d behind %d running plans, %v; want 3", len(f.checked), driftChecksPerStep, err)
	}
	if got := counterValue(t, checker.checks.WithLabelValues("skipped")); got != driftChecksPerStep {
		t.Fatalf("skipped = %v", got)
	}
}

// A failed check does not stop the others, and the step is retried.
func TestDriftCheckerFailureStopsNothingElse(t *testing.T) {
	f := newDriftFleet()
	f.add(1, 3)
	boom := errors.New("store down")
	f.fail[f.assignments[1][1].ID] = boom
	now := time.Now()
	checker := newTestDriftChecker(t, f, &now)
	key := ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}
	result, err := checker.Reconcile(context.Background(), key)
	if !errors.Is(err, boom) || result.RequeueAfter != 0 || len(f.checked) != 2 {
		t.Fatalf("reconcile = %+v, %v; checked %d", result, err, len(f.checked))
	}
	if got := counterValue(t, checker.failures); got != 1 {
		t.Fatalf("failures = %v", got)
	}
	delete(f.fail, f.assignments[1][1].ID)
	if _, err := checker.Reconcile(context.Background(), key); err != nil || len(f.checked) != 3 {
		t.Fatalf("retry checked %d, %v; want 3", len(f.checked), err)
	}
}

func TestDriftCheckerStopsWhenCancelled(t *testing.T) {
	f := newDriftFleet()
	f.add(1, 2)
	now := time.Now()
	checker := newTestDriftChecker(t, f, &now)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := checker.Reconcile(ctx, ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}); !errors.Is(err, context.Canceled) || len(f.checked) != 0 {
		t.Fatalf("cancelled step = %v, checked %d", err, len(f.checked))
	}
}

// enforceFleet is an in-memory list of checks waiting to be enforced.
type enforceFleet struct {
	checks   []resource.ConfigReconciliation
	pending  map[resource.ID]bool // its plan still runs
	fail     map[resource.ID]error
	handled  []resource.ID
	actors   []domain.AuditActor
	cutoffs  []time.Time
	outcomes map[resource.ID]string
}

func (f *enforceFleet) ListConfigChecksToEnforce(_ context.Context, _ domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigReconciliation, error) {
	f.cutoffs = append(f.cutoffs, cutoff)
	var found []resource.ConfigReconciliation
	for _, check := range f.checks {
		if check.ID > after && len(found) < limit && !slices.Contains(f.handled, check.ID) {
			found = append(found, check)
		}
	}
	return found, nil
}

func (f *enforceFleet) EnforceConfigCheck(ctx context.Context, check resource.ConfigReconciliation, _ time.Duration, _ time.Time) (*resource.EnforceResult, error) {
	actor, _ := domain.AuditActorFrom(ctx)
	f.actors = append(f.actors, actor)
	if err := f.fail[check.ID]; err != nil {
		return nil, err
	}
	if f.pending[check.ID] {
		return nil, nil
	}
	f.handled = append(f.handled, check.ID)
	return &resource.EnforceResult{Outcome: f.outcomes[check.ID]}, nil
}

func TestDriftCheckerEnforcesCompletedChecksInBounds(t *testing.T) {
	fleet := newDriftFleet()
	fleet.add(1, 1)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	enforce := &enforceFleet{pending: map[resource.ID]bool{}, fail: map[resource.ID]error{}, outcomes: map[resource.ID]string{}}
	for i := range enforceChecksPerStep + 5 {
		enforce.checks = append(enforce.checks, resource.ConfigReconciliation{ID: resource.ID(fmt.Sprintf("%036d", i+1))})
	}
	registry := prometheus.NewRegistry()
	checker, err := NewDriftChecker(DriftCheckerDependencies{Due: fleet, Checker: fleet, Enforce: enforce, Enforcer: enforce, Registerer: registry}, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	checker.now = func() time.Time { return now }
	key := ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}

	// Plans that still run stay for the next step and use no budget; a failure
	// does not stop the others and is retried.
	enforce.pending[enforce.checks[0].ID] = true
	enforce.fail[enforce.checks[1].ID] = errors.New("storage is down")
	if _, err := checker.Reconcile(context.Background(), key); err == nil {
		t.Fatal("a failed enforcement was not reported")
	}
	if len(enforce.handled) != enforceChecksPerStep {
		t.Fatalf("handled %d checks in one step, want %d", len(enforce.handled), enforceChecksPerStep)
	}
	if slices.Contains(enforce.handled, enforce.checks[0].ID) || slices.Contains(enforce.handled, enforce.checks[1].ID) {
		t.Fatal("a pending or failed check was marked handled")
	}
	for _, actor := range enforce.actors {
		if actor.Source != EnforceAuditSource {
			t.Fatalf("enforcement audited as %q", actor.Source)
		}
	}
	// Only checks started within the interval are enforced.
	if want := now.Add(-15 * time.Minute); !enforce.cutoffs[0].Equal(want) {
		t.Fatalf("cutoff = %s, want %s", enforce.cutoffs[0], want)
	}

	delete(enforce.pending, enforce.checks[0].ID)
	delete(enforce.fail, enforce.checks[1].ID)
	if _, err := checker.Reconcile(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	if len(enforce.handled) != len(enforce.checks) {
		t.Fatalf("handled %d of %d checks", len(enforce.handled), len(enforce.checks))
	}
}

func TestNewDriftCheckerNeedsBothEnforcementParts(t *testing.T) {
	f := newDriftFleet()
	enforce := &enforceFleet{}
	if _, err := NewDriftChecker(DriftCheckerDependencies{Due: f, Checker: f, Enforce: enforce}, time.Hour); err == nil {
		t.Error("a source without an enforcer was accepted")
	}
	if _, err := NewDriftChecker(DriftCheckerDependencies{Due: f, Checker: f, Enforcer: enforce}, time.Hour); err == nil {
		t.Error("an enforcer without a source was accepted")
	}
}

type catalogSync struct {
	workspaces []domain.WorkspaceID
	err        error
}

func (c *catalogSync) SyncConfigCatalogs(_ context.Context, workspaceID domain.WorkspaceID, _ time.Time) error {
	c.workspaces = append(c.workspaces, workspaceID)
	return c.err
}

// TestDriftCheckerSyncsCatalogsEveryStepAndReportsFailure: catalogs are signed
// again by every step of a workspace, and a failure is retried like any other.
func TestDriftCheckerSyncsCatalogsEveryStepAndReportsFailure(t *testing.T) {
	f := newDriftFleet()
	f.add(1, 1)
	sync := &catalogSync{}
	now := time.Now()
	checker, err := NewDriftChecker(DriftCheckerDependencies{Due: f, Checker: f, Catalogs: sync, Registerer: prometheus.NewRegistry()}, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	checker.now = func() time.Time { return now }
	key := ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}
	if _, err := checker.Reconcile(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if _, err := checker.Reconcile(context.Background(), key); err != nil || !slices.Equal(sync.workspaces, []domain.WorkspaceID{1, 1}) {
		t.Fatalf("synced %v, %v", sync.workspaces, err)
	}
	boom := errors.New("signer down")
	sync.err = boom
	if _, err := checker.Reconcile(context.Background(), key); !errors.Is(err, boom) {
		t.Fatalf("reconcile = %v", err)
	}
}

// An event brings a check forward, at most once per cooldown however many
// events there were (vision F5).
func TestDriftCheckerChecksAfterAnEventOncePerCooldown(t *testing.T) {
	f := newDriftFleet()
	f.add(1, 2)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	checker := newTestDriftChecker(t, f, &now)
	key := ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}
	id := f.assignments[1][0].ID
	step := func(after time.Duration, want int) {
		t.Helper()
		now = now.Add(after)
		if _, err := checker.Reconcile(context.Background(), key); err != nil || len(f.triggered) != want {
			t.Fatalf("early checks = %d, %v; want %d", len(f.triggered), err, want)
		}
	}
	step(0, 0)
	f.event[id] = true
	step(driftEventCooldown-time.Second, 0)
	step(time.Second, 1)
	if f.triggered[0] != id || len(f.checked) != 3 {
		t.Fatalf("checked %v, early %v", f.checked, f.triggered)
	}
	f.event[id] = true
	step(time.Minute, 1)
	f.event[id] = true
	step(driftEventCooldown, 2)
}

// Early checks use what the interval checks leave of the step's budget.
func TestDriftCheckerEarlyChecksShareTheBudget(t *testing.T) {
	f := newDriftFleet()
	f.add(1, driftChecksPerStep+5)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	checker := newTestDriftChecker(t, f, &now)
	for i, assignment := range f.assignments[1] {
		// Five are due by the interval; the rest were checked but had an event.
		f.lastCheck[assignment.ID], f.event[assignment.ID] = now.Add(-driftEventCooldown), true
		if i < 5 {
			f.lastCheck[assignment.ID], f.event[assignment.ID] = now.Add(-time.Hour), false
		}
	}
	key := ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}
	if _, err := checker.Reconcile(context.Background(), key); err != nil || len(f.checked) != driftChecksPerStep || len(f.triggered) != driftChecksPerStep-5 {
		t.Fatalf("checked %d, early %d, %v", len(f.checked), len(f.triggered), err)
	}
}

// With an interval no longer than the cooldown, events add nothing.
func TestDriftCheckerIgnoresEventsWithAShortInterval(t *testing.T) {
	f := newDriftFleet()
	f.add(1, 1)
	now := time.Now()
	checker, err := NewDriftChecker(DriftCheckerDependencies{Due: f, Checker: f}, driftEventCooldown)
	if err != nil {
		t.Fatal(err)
	}
	checker.now = func() time.Time { return now }
	id := f.assignments[1][0].ID
	f.lastCheck[id], f.event[id] = now.Add(-driftEventCooldown+time.Second), true
	if _, err := checker.Reconcile(context.Background(), ResourceKey{Kind: checker.Kind(), WorkspaceID: 1, ID: driftKeyID}); err != nil || len(f.checked) != 0 {
		t.Fatalf("checked %d, %v", len(f.checked), err)
	}
}
