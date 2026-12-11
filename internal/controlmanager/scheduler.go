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

// ScheduleResourceKind is the kind of the keys of the Scheduler.
const ScheduleResourceKind ResourceKind = "schedule"

const (
	// scheduleResync bounds how long a schedule nobody woke waits, for example
	// after the replica holding its requeue died.
	scheduleResync = 30 * time.Second
	// scheduleMaxRequeue bounds the drift after a clock jump or a lost event.
	scheduleMaxRequeue  = 5 * time.Minute
	scheduleStepTimeout = time.Minute
	// scheduleRetryMax stays below the shortest starting deadline, so a failed
	// firing is tried again while it may still start.
	scheduleRetryMax = 30 * time.Second
)

// SchedulerDependencies are what a Scheduler works with.
type SchedulerDependencies struct {
	Schedules interface {
		ListScheduleKeys(ctx context.Context, after resource.ScheduleKey, limit int) ([]resource.ScheduleKey, error)
		GetSchedule(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.Schedule, error)
	}
	// Firer decides and writes one firing (service.ManagedResourceService).
	Firer interface {
		FireSchedule(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, now time.Time) (*resource.ScheduleFiring, error)
	}
	Registerer prometheus.Registerer
	Logger     *slog.Logger
}

// Scheduler is the controller that fires due schedules (ADR-073 §7, ADR-074
// §5). The engine's lease per schedule only saves work: the firing itself is
// written so that two steps cannot both create it.
type Scheduler struct {
	deps SchedulerDependencies
	now  func() time.Time

	firings  *prometheus.CounterVec
	failures prometheus.Counter
}

// NewScheduler builds a Scheduler. Registerer and Logger may be nil.
func NewScheduler(deps SchedulerDependencies) (*Scheduler, error) {
	if deps.Schedules == nil || deps.Firer == nil {
		return nil, errors.New("the scheduler needs the schedules and a way to fire them")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	s := &Scheduler{deps: deps, now: time.Now,
		firings: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Name: "schedule_firings_total",
			Help: "Scheduled times handled, by outcome (fired, skipped, refused, missed, suspended)."}, []string{"outcome"}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "schedule_failures_total",
			Help: "Steps of schedules that failed and will be retried."})}
	telemetry.MustRegister(deps.Registerer, s.firings, s.failures)
	return s, nil
}

func (s *Scheduler) Name() string       { return "schedule" }
func (s *Scheduler) Kind() ResourceKind { return ScheduleResourceKind }

// Settings are the Scheduler's own engine settings.
func (s *Scheduler) Settings() ControllerConfig {
	return ControllerConfig{Workers: 1, StepTimeout: scheduleStepTimeout, ResyncInterval: scheduleResync,
		RetryBaseDelay: time.Second, RetryMaxDelay: scheduleRetryMax}
}

// List pages through the enabled schedules of every workspace.
func (s *Scheduler) List(ctx context.Context, after ResourceKey, limit int) ([]ResourceKey, error) {
	schedules, err := s.deps.Schedules.ListScheduleKeys(ctx, resource.ScheduleKey{WorkspaceID: after.WorkspaceID, ID: resource.ID(after.ID)}, limit)
	if err != nil {
		return nil, err
	}
	keys := make([]ResourceKey, 0, len(schedules))
	for _, schedule := range schedules {
		keys = append(keys, ResourceKey{Kind: ScheduleResourceKind, WorkspaceID: schedule.WorkspaceID, ID: string(schedule.ID)})
	}
	return keys, nil
}

// Reconcile fires the schedule if it is due and asks to run again at its next
// firing. A disabled or deleted schedule is not requeued: enabling it wakes it.
func (s *Scheduler) Reconcile(ctx context.Context, key ResourceKey) (result ReconcileResult, retErr error) {
	id, err := resource.ParseResourceID(key.ID)
	if err != nil {
		return ReconcileResult{}, Permanent(err)
	}
	completed := false
	defer func() {
		// A panic is a failure too; the engine recovers it.
		if !completed || retErr != nil && !errors.Is(retErr, context.Canceled) {
			s.failures.Inc()
		}
	}()
	result, retErr = s.step(ctx, key.WorkspaceID, id)
	completed = true
	return result, retErr
}

func (s *Scheduler) step(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (ReconcileResult, error) {
	next, err := s.nextFireAt(ctx, workspaceID, id)
	if err != nil || next == nil {
		return ReconcileResult{}, err
	}
	if !next.After(s.now()) {
		firing, err := s.deps.Firer.FireSchedule(ctx, workspaceID, id, s.now())
		if err != nil {
			return ReconcileResult{}, fmt.Errorf("fire schedule %s: %w", id, err)
		}
		if firing != nil {
			s.firings.WithLabelValues(string(firing.Outcome)).Inc()
			s.deps.Logger.Info("schedule handled", "schedule_id", id, "workspace_id", workspaceID, "outcome", firing.Outcome,
				"reason", firing.Reason, "scheduled_for", firing.ScheduledFor, "operation_id", firing.OperationID)
		}
		if next, err = s.nextFireAt(ctx, workspaceID, id); err != nil || next == nil {
			return ReconcileResult{}, err
		}
	}
	delay := min(next.Sub(s.now()), scheduleMaxRequeue)
	if delay <= 0 {
		// Another writer is ahead of this read; do not spin on it.
		delay = time.Second
	}
	return ReconcileResult{RequeueAfter: delay}, nil
}

// nextFireAt is nil for a schedule that will not fire: disabled or gone.
func (s *Scheduler) nextFireAt(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*time.Time, error) {
	schedule, err := s.deps.Schedules.GetSchedule(ctx, workspaceID, string(id))
	if errors.Is(err, resource.ErrScheduleNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read schedule %s: %w", id, err)
	}
	if !schedule.Enabled {
		return nil, nil
	}
	return schedule.Status.NextFireAt, nil
}
