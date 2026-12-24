package controlmanager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

// Drift checks (vision F1, decision D6): the Control Manager re-observes the
// Hosts of every config assignment in detect mode once per interval, by
// requesting an ordinary plan with no creator. A check observes and changes
// no Host. What is due comes from the reconciliation history, so a restart or
// a second replica repeats nothing.
//
// An assignment that changed, or whose Host had an event (vision F5), is
// checked before its interval, but not within driftEventCooldown of its latest
// check. A Host therefore gets at most one early check of an assignment per
// cooldown, however many events it had.

const (
	// driftCadence is the time between two steps of a workspace.
	driftCadence     = time.Minute
	driftStepTimeout = 2 * time.Minute
	// driftEventCooldown is the shortest time between a check and the next one
	// an event asks for. With an interval this short, events add nothing.
	driftEventCooldown = 5 * time.Minute
	// driftChecksPerStep bounds the plans, and so the Operations, one step
	// creates; assignments left over wait for the next step.
	driftChecksPerStep = 20
	// driftMaxPages bounds the pages of due assignments one step reads.
	driftMaxPages = 10
	// driftKeyID names the one key a workspace has.
	driftKeyID = "assignments"
	// DriftAuditSource names the Control Manager as the actor of a check.
	DriftAuditSource = "drift-check"
	// EnforceAuditSource names it as the actor of an enforce apply.
	EnforceAuditSource = "drift-enforce"
	// enforceChecksPerStep bounds the checks one step handles in enforce mode.
	enforceChecksPerStep = 20
	// MinDriftCheckInterval is the shortest check interval the checker accepts.
	MinDriftCheckInterval = time.Minute
)

// DriftCheckerDependencies are what a DriftChecker works with.
type DriftCheckerDependencies struct {
	// Due finds the workspaces with assignments and the assignments due.
	Due interface {
		ListConfigWorkspaces(ctx context.Context, after domain.WorkspaceID, limit int) ([]domain.WorkspaceID, error)
		ListConfigAssignmentsDueForCheck(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error)
		ListConfigAssignmentsWithEvents(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error)
	}
	// Checker makes and records one check (service.ManagedResourceService).
	Checker interface {
		CheckConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigReconciliation, error)
		CheckTriggeredConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigReconciliation, error)
	}
	// Enforce, when set with Enforcer, applies what completed checks of enforce
	// assignments found (vision F2).
	Enforce interface {
		ListConfigChecksToEnforce(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigReconciliation, error)
	}
	Enforcer interface {
		EnforceConfigCheck(ctx context.Context, check resource.ConfigReconciliation, interval time.Duration, now time.Time) (*resource.EnforceResult, error)
	}
	// Findings, when set, records what ended checks found, which decides how
	// long they are kept (ADR-119).
	Findings interface {
		SettleConfigChecks(ctx context.Context, workspaceID domain.WorkspaceID, now time.Time) error
	}
	// Catalogs, when set, issues and re-signs the catalogs of assignments with
	// local convergence after each step (vision F4).
	Catalogs interface {
		SyncConfigCatalogs(ctx context.Context, workspaceID domain.WorkspaceID, now time.Time) error
	}
	Registerer prometheus.Registerer
	Logger     *slog.Logger
}

// DriftChecker is the controller that keeps every detect-mode assignment
// checked within its interval. It has one key per workspace with assignments.
type DriftChecker struct {
	deps     DriftCheckerDependencies
	interval time.Duration
	now      func() time.Time

	checks   *prometheus.CounterVec
	failures prometheus.Counter
	enforced *prometheus.CounterVec
}

// NewDriftChecker builds a DriftChecker. interval must be at least
// MinDriftCheckInterval; Registerer and Logger may be nil.
func NewDriftChecker(deps DriftCheckerDependencies, interval time.Duration) (*DriftChecker, error) {
	if deps.Due == nil || deps.Checker == nil || interval < MinDriftCheckInterval {
		return nil, fmt.Errorf("drift checks need their stores and an interval of at least %s", MinDriftCheckInterval)
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if (deps.Enforce == nil) != (deps.Enforcer == nil) {
		return nil, errors.New("enforcement needs both its source and its enforcer")
	}
	c := &DriftChecker{deps: deps, interval: interval, now: time.Now,
		checks: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Name: "drift_checks_total",
			Help: "Drift checks of config assignments, by outcome (observing, refused, skipped)."}, []string{"outcome"}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "drift_check_failures_total",
			Help: "Steps of the drift checker that failed and will be retried."}),
		enforced: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Name: "drift_enforcements_total",
			Help: "Completed checks of enforce assignments handled, by outcome (applying, nothing_to_apply, held, skipped)."}, []string{"outcome"})}
	telemetry.MustRegister(deps.Registerer, c.checks, c.failures, c.enforced)
	return c, nil
}

func (c *DriftChecker) Name() string       { return "drift-check" }
func (c *DriftChecker) Kind() ResourceKind { return ResourceKind(c.Name()) }

// Settings are the checker's own engine settings. A failed step is tried
// again after the cadence.
func (c *DriftChecker) Settings() ControllerConfig {
	return ControllerConfig{Workers: 1, StepTimeout: driftStepTimeout, ResyncInterval: driftCadence,
		RetryBaseDelay: driftCadence, RetryMaxDelay: driftCadence}
}

// List returns one key per workspace that has config assignments.
func (c *DriftChecker) List(ctx context.Context, after ResourceKey, limit int) ([]ResourceKey, error) {
	workspaces, err := c.deps.Due.ListConfigWorkspaces(ctx, after.WorkspaceID, limit)
	if err != nil {
		return nil, err
	}
	keys := make([]ResourceKey, 0, len(workspaces))
	for _, id := range workspaces {
		keys = append(keys, ResourceKey{Kind: c.Kind(), WorkspaceID: id, ID: driftKeyID})
	}
	return keys, nil
}

// Reconcile checks at most driftChecksPerStep due assignments of the workspace.
func (c *DriftChecker) Reconcile(ctx context.Context, key ResourceKey) (result ReconcileResult, retErr error) {
	completed := false
	defer func() {
		// A panic is a failure too; the engine recovers it.
		if !completed || retErr != nil && !errors.Is(retErr, context.Canceled) {
			c.failures.Inc()
		}
	}()
	retErr = c.step(ctx, key.WorkspaceID)
	completed = true
	if retErr != nil {
		return ReconcileResult{}, retErr
	}
	return ReconcileResult{RequeueAfter: driftCadence}, nil
}

func (c *DriftChecker) step(ctx context.Context, workspaceID domain.WorkspaceID) error {
	now := c.now()
	ctx = domain.WithAuditActor(ctx, domain.AuditActor{Source: DriftAuditSource})
	// Both passes share one budget of plans per step; the interval goes first.
	made := 0
	failed := c.check(ctx, workspaceID, now, driftPass{trigger: "interval", cutoff: now.Add(-c.interval),
		list: c.deps.Due.ListConfigAssignmentsDueForCheck, check: c.deps.Checker.CheckConfigAssignment}, &made)
	if c.interval > driftEventCooldown {
		failed = errors.Join(failed, c.check(ctx, workspaceID, now, driftPass{trigger: "event", cutoff: now.Add(-driftEventCooldown),
			list: c.deps.Due.ListConfigAssignmentsWithEvents, check: c.deps.Checker.CheckTriggeredConfigAssignment}, &made))
	}
	failed = errors.Join(failed, c.enforce(ctx, workspaceID, now))
	if c.deps.Findings != nil {
		if err := c.deps.Findings.SettleConfigChecks(ctx, workspaceID, now); err != nil {
			failed = errors.Join(failed, fmt.Errorf("record what checks found: %w", err))
		}
	}
	if c.deps.Catalogs != nil {
		if err := c.deps.Catalogs.SyncConfigCatalogs(ctx, workspaceID, now); err != nil {
			failed = errors.Join(failed, fmt.Errorf("sync catalogs: %w", err))
		}
	}
	return failed
}

// driftPass is one way of finding assignments to check.
type driftPass struct {
	trigger string
	// cutoff is the latest start of a previous check that still allows one now.
	cutoff time.Time
	list   func(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error)
	check  func(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigReconciliation, error)
}

// check checks what the pass finds until made reaches the budget of the step.
func (c *DriftChecker) check(ctx context.Context, workspaceID domain.WorkspaceID, now time.Time, pass driftPass, made *int) error {
	var failed error
	var after resource.ID
	// Assignments whose plan still runs are skipped without using the budget,
	// so they cannot starve the ones behind them; driftMaxPages bounds the scan.
	for page := 0; page < driftMaxPages && *made < driftChecksPerStep; page++ {
		due, err := pass.list(ctx, workspaceID, pass.cutoff, after, driftChecksPerStep)
		if err != nil {
			return errors.Join(failed, err)
		}
		for i := range due {
			if *made == driftChecksPerStep {
				break
			}
			assignment := &due[i]
			after = assignment.ID
			entry, err := pass.check(ctx, assignment, now)
			if err != nil {
				// The rest are still checked; this one is tried at the next step.
				failed = errors.Join(failed, fmt.Errorf("check assignment %s: %w", assignment.ID, err))
				continue
			}
			if entry == nil {
				// Most assignments of the event pass match no changed Host.
				if pass.trigger == "interval" {
					c.checks.WithLabelValues("skipped").Inc()
				}
				continue
			}
			*made++
			c.checks.WithLabelValues(entry.Outcome).Inc()
			c.deps.Logger.Info("drift check handled", "assignment_id", assignment.ID, "workspace_id", workspaceID,
				"trigger", pass.trigger, "outcome", entry.Outcome, "plan_id", entry.PlanID, "message", entry.Message)
		}
		if len(due) < driftChecksPerStep {
			break
		}
	}
	return failed
}

// enforce applies what completed checks of enforce assignments found. A check
// whose plan still runs stays for the next step; one older than the interval is
// no longer enforced, since the next check replaces it.
func (c *DriftChecker) enforce(ctx context.Context, workspaceID domain.WorkspaceID, now time.Time) error {
	if c.deps.Enforce == nil {
		return nil
	}
	ctx = domain.WithAuditActor(ctx, domain.AuditActor{Source: EnforceAuditSource})
	var failed error
	handled := 0
	var after resource.ID
	for page := 0; page < driftMaxPages && handled < enforceChecksPerStep; page++ {
		checks, err := c.deps.Enforce.ListConfigChecksToEnforce(ctx, workspaceID, now.Add(-c.interval), after, enforceChecksPerStep)
		if err != nil {
			return errors.Join(failed, err)
		}
		for _, check := range checks {
			if handled == enforceChecksPerStep {
				break
			}
			after = check.ID
			result, err := c.deps.Enforcer.EnforceConfigCheck(ctx, check, c.interval, now)
			if err != nil {
				failed = errors.Join(failed, fmt.Errorf("enforce check %s: %w", check.ID, err))
				continue
			}
			if result == nil {
				continue
			}
			handled++
			c.enforced.WithLabelValues(result.Outcome).Inc()
			if result.Outcome == resource.EnforceApplying || result.Outcome == resource.EnforceHeld {
				c.deps.Logger.Info("drift enforcement handled", "assignment_id", check.AssignmentID, "workspace_id", workspaceID,
					"outcome", result.Outcome, "operations", result.Operations, "message", result.Message)
			}
		}
		if len(checks) < enforceChecksPerStep {
			break
		}
	}
	return failed
}
