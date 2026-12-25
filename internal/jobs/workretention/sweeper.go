// Package workretention deletes finished work that reached its age (ADR-119):
// drift checks that found nothing, runs, and changes with what they found.
package workretention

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

const (
	// batch bounds the plans or runs of one transaction, so that none holds
	// the database for long.
	batch = 100
	// leaseTTL outlasts a batch by a wide margin; each batch renews it.
	leaseTTL = 2 * time.Minute
	// AuditSource names the sweeper as the actor of a deletion.
	AuditSource = "work-retention"
)

// times says when the sweeper works.
type times struct {
	first time.Duration // after the start
	every time.Duration // between passes
	pause time.Duration // after a batch that deleted something, so other writers get their turn
	pass  time.Duration // the longest pass; the next one goes on from there
	walk  time.Duration // between walks over everything old, which find what was kept before
}

var defaultTimes = times{first: time.Minute, every: 10 * time.Minute, pause: 50 * time.Millisecond, pass: 5 * time.Minute, walk: 24 * time.Hour}

// Ages say how long finished work is kept; 0 keeps it for ever.
type Ages struct {
	QuietChecks time.Duration
	Runs        time.Duration
	Changes     time.Duration
}

// Any reports whether anything is ever deleted.
func (a Ages) Any() bool { return a.QuietChecks > 0 || a.Runs > 0 || a.Changes > 0 }

// step is one kind of work with its age. Workflow runs go before the plans
// they applied, which they hold.
type step struct {
	kind resource.WorkKind
	age  time.Duration
}

func (a Ages) steps() []step {
	return []step{{resource.WorkWorkflowRuns, a.Changes}, {resource.WorkPlans, a.Changes}, {resource.WorkPlanHistory, a.Changes},
		{resource.WorkQuietChecks, a.QuietChecks}, {resource.WorkRuns, a.Runs}}
}

// Sweeper deletes finished work, batch by batch.
type Sweeper struct {
	deleter resource.WorkDeleter
	leases  resource.LeaseStore
	owner   string
	ages    Ages
	logger  *slog.Logger
	now     func() time.Time
	times   times

	// next is where each kind goes on, so that a pass does not read again
	// what an earlier one kept. walked is when they last started over.
	next   map[resource.WorkKind]resource.WorkCursor
	walked time.Time

	deleted  *prometheus.CounterVec
	failures prometheus.Counter
	panics   *telemetry.JobPanics
}

// New builds a Sweeper. leases is nil when one process owns the database;
// registerer and logger may be nil.
func New(deleter resource.WorkDeleter, leases resource.LeaseStore, ages Ages, registerer prometheus.Registerer, logger *slog.Logger) (*Sweeper, error) {
	if deleter == nil || !ages.Any() || ages.QuietChecks < 0 || ages.Runs < 0 || ages.Changes < 0 {
		return nil, errors.New("work retention needs a store and at least one positive age")
	}
	owner, err := resource.NewResourceID()
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Sweeper{deleter: deleter, leases: leases, owner: string(owner), ages: ages, logger: logger, now: time.Now, times: defaultTimes,
		next: map[resource.WorkKind]resource.WorkCursor{},
		deleted: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Name: "work_deleted_total",
			Help: "Finished work deleted by retention, by what it was (run, plan, check, workflow_run)."}, []string{"what"}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "work_retention_failures_total",
			Help: "Work retention passes that failed and will be repeated."}),
		panics: telemetry.NewJobPanics(registerer, logger, "work-retention")}
	telemetry.MustRegister(registerer, s.deleted, s.failures)
	return s, nil
}

// Start runs until ctx ends. A failed pass is logged and repeated later.
func (s *Sweeper) Start(ctx context.Context) error {
	s.logger.Info("finished work is deleted after its age", "quiet_checks", s.ages.QuietChecks, "runs", s.ages.Runs, "changes", s.ages.Changes)
	for delay := s.times.first; sleep(ctx, delay); delay = s.times.every {
		if err := s.Once(ctx); err != nil && ctx.Err() == nil {
			s.failures.Inc()
			s.logger.Error("work retention pass failed", "error", err)
		}
	}
	return nil
}

// Once runs one pass. With several servers a lease lets one of them work at a
// time; the others do nothing.
func (s *Sweeper) Once(ctx context.Context) error { return s.panics.Catch(ctx, s.pass) }

func (s *Sweeper) pass(ctx context.Context) error {
	ctx = domain.WithAuditActor(ctx, domain.AuditActor{Source: AuditSource})
	renew := func() error { return nil }
	if s.leases != nil {
		lease, acquired, err := s.leases.AcquireResourceLease(ctx, resource.Lease{Kind: "work-retention", WorkspaceID: domain.DefaultWorkspaceID,
			ID: "work", Owner: s.owner}, s.now(), leaseTTL)
		if err != nil || !acquired {
			return err
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			if err := s.leases.ReleaseResourceLease(releaseCtx, lease); err != nil {
				s.logger.Warn("release work retention lease failed; it expires by itself", "error", err)
			}
		}()
		renew = func() error {
			renewed, ok, err := s.leases.RenewResourceLease(ctx, lease, s.now(), leaseTTL)
			if err == nil && !ok {
				err = errors.New("work retention lease lost")
			}
			if err == nil {
				lease = renewed
			}
			return err
		}
	}
	started := s.now()
	if started.Sub(s.walked) >= s.times.walk {
		s.walked = started
		clear(s.next)
	}
	var total resource.WorkDeletion
	var failed error
	for _, step := range s.ages.steps() {
		if step.age <= 0 {
			continue
		}
		// A kind that fails or panics does not keep the others from their turn.
		err := s.panics.Catch(ctx, func(ctx context.Context) error {
			return s.sweep(ctx, step.kind, started.Add(-step.age), started.Add(s.times.pass), renew, &total)
		})
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("delete old %s: %w", step.kind, err))
		}
		if ctx.Err() != nil {
			break
		}
	}
	if total.Total() > 0 {
		s.logger.Info("old work deleted", "runs", total.Operations, "plans", total.Plans, "checks", total.Checks, "workflow_runs", total.WorkflowRuns)
	}
	return failed
}

func (s *Sweeper) sweep(ctx context.Context, kind resource.WorkKind, cutoff, deadline time.Time, renew func() error, total *resource.WorkDeletion) error {
	for s.now().Before(deadline) {
		if err := renew(); err != nil {
			return err
		}
		got, err := s.deleter.DeleteFinishedWork(ctx, kind, cutoff, s.next[kind], batch)
		total.Operations += got.Operations
		total.Plans += got.Plans
		total.Checks += got.Checks
		total.WorkflowRuns += got.WorkflowRuns
		s.deleted.WithLabelValues("run").Add(float64(got.Operations))
		s.deleted.WithLabelValues("plan").Add(float64(got.Plans))
		s.deleted.WithLabelValues("check").Add(float64(got.Checks))
		s.deleted.WithLabelValues("workflow_run").Add(float64(got.WorkflowRuns))
		if err != nil {
			return err
		}
		s.next[kind] = got.Next
		if got.Done {
			return nil
		}
		if got.Total() > 0 && !sleep(ctx, s.times.pause) {
			return ctx.Err()
		}
	}
	return nil
}

// sleep waits for d and reports false when ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
