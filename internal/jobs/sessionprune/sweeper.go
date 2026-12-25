// Package sessionprune deletes login sessions of all users that ended long
// ago. Without it they are removed only at the same user's next login.
package sessionprune

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

const (
	// batch bounds one delete so a first sweep over a large backlog never
	// holds the database for long.
	batch    = 500
	interval = time.Hour
)

// Sweeper periodically prunes ended sessions. It is idempotent, so several
// replicas may run it.
type Sweeper struct {
	sessions domain.SessionPruner
	logger   *slog.Logger
	now      func() time.Time
	every    time.Duration
	pruned   prometheus.Counter
	failures prometheus.Counter
	panics   *telemetry.JobPanics
}

// New builds a Sweeper. registerer and logger may be nil.
func New(sessions domain.SessionPruner, registerer prometheus.Registerer, logger *slog.Logger) (*Sweeper, error) {
	if sessions == nil {
		return nil, errors.New("session pruning needs a store")
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Sweeper{sessions: sessions, logger: logger, now: time.Now, every: interval,
		pruned: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "sessions_pruned_total",
			Help: "Ended login sessions deleted by the periodic prune."}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "session_prune_failures_total",
			Help: "Session prunes that failed."}),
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

func (s *Sweeper) sweep(ctx context.Context) error {
	cutoff := s.now().Add(-domain.SessionHistory)
	for {
		n, err := s.sessions.PruneSessions(ctx, cutoff, batch)
		s.pruned.Add(float64(n))
		if n > 0 {
			s.logger.Info("ended sessions pruned", "sessions", n)
		}
		if err != nil {
			return err
		}
		if n < batch {
			return nil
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
