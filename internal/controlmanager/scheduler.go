package controlmanager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/telemetry"
)

const (
	scheduleSweepEvery = 30 * time.Second
	// scheduleSweepTimeout stays below scheduleLeaseTTL, so a sweep ends while
	// its lease still keeps other replicas out.
	scheduleSweepTimeout = time.Minute
	scheduleLeaseTTL     = 2 * time.Minute
	schedulePageSize     = 200
)

// SchedulerDependencies are what a Scheduler works with.
type SchedulerDependencies struct {
	Due interface {
		ListDueSchedules(ctx context.Context, now time.Time, after resource.ID, limit int) ([]resource.ScheduleKey, error)
	}
	// Firer decides and writes one firing (service.ManagedResourceService).
	Firer interface {
		FireSchedule(ctx context.Context, workspaceID int, id resource.ID, now time.Time) (*resource.ScheduleFiring, error)
	}
	// Leases lets one replica sweep at a time; nil where only one Control
	// Manager can run (SQLite).
	Leases     resource.LeaseStore
	Registerer prometheus.Registerer
	Logger     *slog.Logger
}

// Scheduler fires due schedules (ADR-073 §7). The lease only saves work: the
// firing itself is written so that two sweeps cannot both create it.
type Scheduler struct {
	deps  SchedulerDependencies
	owner string
	now   func() time.Time
	every time.Duration

	firings  *prometheus.CounterVec
	failures prometheus.Counter
}

// NewScheduler builds a Scheduler. Leases, Registerer and Logger may be nil.
func NewScheduler(deps SchedulerDependencies) (*Scheduler, error) {
	if deps.Due == nil || deps.Firer == nil {
		return nil, errors.New("the scheduler needs the due schedules and a way to fire them")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	owner, err := resource.NewResourceID()
	if err != nil {
		return nil, fmt.Errorf("generate scheduler owner: %w", err)
	}
	s := &Scheduler{deps: deps, owner: string(owner), now: time.Now, every: scheduleSweepEvery,
		firings: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Name: "schedule_firings_total",
			Help: "Scheduled times handled, by outcome (fired, skipped, refused, missed, suspended)."}, []string{"outcome"}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "schedule_failures_total",
			Help: "Sweeps and firings of schedules that failed and will be retried."})}
	telemetry.MustRegister(deps.Registerer, s.firings, s.failures)
	return s, nil
}

// Start sweeps until ctx ends.
func (s *Scheduler) Start(ctx context.Context) error {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		s.sweep(ctx)
		timer.Reset(s.every)
	}
}

func (s *Scheduler) sweep(ctx context.Context) {
	defer func() {
		if recovered := recover(); recovered != nil {
			s.failures.Inc()
			s.deps.Logger.Error("schedule sweep panicked", "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
		}
	}()
	if err := s.Once(ctx); err != nil && ctx.Err() == nil {
		s.failures.Inc()
		s.deps.Logger.Error("schedule sweep failed", "error", err)
	}
}

// Once fires every due schedule once. One schedule's failure does not stop
// the others.
func (s *Scheduler) Once(ctx context.Context) (retErr error) {
	ctx, cancel := context.WithTimeout(ctx, scheduleSweepTimeout)
	defer cancel()
	if s.deps.Leases != nil {
		lease, acquired, err := s.deps.Leases.AcquireResourceLease(ctx, resource.Lease{
			Kind: "schedule-firing", WorkspaceID: domain.DefaultWorkspaceID, ID: "schedules", Owner: s.owner,
		}, s.now(), scheduleLeaseTTL)
		if err != nil {
			return fmt.Errorf("acquire scheduler lease: %w", err)
		}
		if !acquired {
			return nil
		}
		defer func() {
			releaseCtx, release := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer release()
			if err := s.deps.Leases.ReleaseResourceLease(releaseCtx, lease); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("release scheduler lease: %w", err))
			}
		}()
	}

	due := s.now()
	var after resource.ID
	var failed []error
	for {
		keys, err := s.deps.Due.ListDueSchedules(ctx, due, after, schedulePageSize)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(failed, err)...)
			}
			firing, err := s.deps.Firer.FireSchedule(ctx, key.WorkspaceID, key.ID, s.now())
			if err != nil {
				failed = append(failed, fmt.Errorf("fire schedule %s: %w", key.ID, err))
				continue
			}
			if firing == nil {
				continue
			}
			s.firings.WithLabelValues(string(firing.Outcome)).Inc()
			s.deps.Logger.Info("schedule handled", "schedule_id", key.ID, "workspace_id", key.WorkspaceID, "outcome", firing.Outcome,
				"reason", firing.Reason, "scheduled_for", firing.ScheduledFor, "operation_id", firing.OperationID)
		}
		if len(keys) < schedulePageSize {
			return errors.Join(failed...)
		}
		after = keys[len(keys)-1].ID
	}
}
