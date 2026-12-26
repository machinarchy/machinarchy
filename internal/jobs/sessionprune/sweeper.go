// Package sessionprune deletes login sessions, API tokens and enrolment tokens
// of all users that ended long ago, failed sign-ins that no longer count, and
// audit events that an owner's prune removed but did not get to delete. Without
// it such sessions are removed only at the same user's next login, and the rest
// never.
package sessionprune

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

const (
	// batch bounds one delete so a first sweep over a large backlog never
	// holds the database for long.
	batch    = 500
	interval = time.Hour
)

// Stores are what the sweeper deletes from; it needs all of them.
type Stores struct {
	Sessions         domain.SessionPruner
	Logins           domain.LoginFailurePruner
	Audit            domain.PrunedAuditRemover
	APITokens        domain.APITokenPruner
	EnrollmentTokens resource.EnrollmentTokenPruner
}

// Sweeper periodically deletes these. It is idempotent, so several replicas may
// run it.
type Sweeper struct {
	stores   Stores
	logger   *slog.Logger
	now      func() time.Time
	every    time.Duration
	pruned   prometheus.Counter
	failures prometheus.Counter
	panics   *telemetry.JobPanics
}

// New builds a Sweeper. registerer and logger may be nil.
func New(stores Stores, registerer prometheus.Registerer, logger *slog.Logger) (*Sweeper, error) {
	if stores.Sessions == nil || stores.Logins == nil || stores.Audit == nil || stores.APITokens == nil || stores.EnrollmentTokens == nil {
		return nil, errors.New("session pruning needs a store for sessions, failed logins, pruned audit events, API tokens and enrolment tokens")
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Sweeper{stores: stores, logger: logger, now: time.Now, every: interval,
		pruned: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "sessions_pruned_total",
			Help: "Ended login sessions deleted by the periodic prune."}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "session_prune_failures_total",
			Help: "Prunes of ended sessions and tokens, old failed logins and pruned audit events that failed."}),
		panics: telemetry.NewJobPanics(registerer, logger, "session-prune")}
	telemetry.MustRegister(registerer, s.pruned, s.failures)
	return s, nil
}

// Once runs one sweep, repeating while full batches come back.
func (s *Sweeper) Once(ctx context.Context) error {
	err := s.panics.Catch(ctx, s.sweep)
	if err != nil {
		s.failures.Inc()
	}
	return err
}

// sweep prunes all of them; one that fails does not keep the others from their turn.
func (s *Sweeper) sweep(ctx context.Context) error {
	now := s.now()
	return errors.Join(
		drain(func() (int, error) {
			n, err := s.stores.Sessions.PruneSessions(ctx, now.Add(-domain.SessionHistory), batch)
			s.pruned.Add(float64(n))
			if n > 0 {
				s.logger.Info("ended sessions pruned", "sessions", n)
			}
			return n, err
		}),
		drain(func() (int, error) {
			n, err := s.stores.Logins.PruneLoginFailures(ctx, now, batch)
			if n > 0 {
				s.logger.Info("old failed logins pruned", "entries", n)
			}
			return n, err
		}),
		drain(func() (int, error) {
			n, err := s.stores.Audit.RemovePrunedAuditEvents(ctx, batch)
			if n > 0 {
				s.logger.Info("audit events left by an earlier prune deleted", "events", n)
			}
			return n, err
		}),
		drain(func() (int, error) {
			n, err := s.stores.APITokens.PruneAPITokens(ctx, now.Add(-domain.TokenHistory), batch)
			if n > 0 {
				s.logger.Info("ended API tokens deleted", "tokens", n)
			}
			return n, err
		}),
		drain(func() (int, error) {
			n, err := s.stores.EnrollmentTokens.PruneEnrollmentTokens(ctx, now.Add(-domain.TokenHistory), batch)
			if n > 0 {
				s.logger.Info("ended enrolment tokens deleted", "tokens", n)
			}
			return n, err
		}))
}

// drain repeats prune while full batches come back.
func drain(prune func() (int, error)) error {
	for {
		if n, err := prune(); err != nil || n < batch {
			return err
		}
	}
}

// Start runs until ctx ends. A failed sweep is logged and retried next tick.
func (s *Sweeper) Start(ctx context.Context) error {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		if err := s.Once(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("session prune failed", "error", err)
		}
		timer.Reset(s.every)
	}
}
