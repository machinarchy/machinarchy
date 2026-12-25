// Package factshistory prunes old entries of the Hosts' fact history.
package factshistory

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

const (
	// batch bounds one delete so a first sweep over a large backlog never
	// holds the database for long.
	batch    = 500
	interval = time.Hour
)

// Sweeper periodically prunes history older than the retention. It is
// idempotent, so several replicas may run it.
type Sweeper struct {
	history   resource.HostFactsHistoryRepository
	retention time.Duration
	logger    *slog.Logger
	now       func() time.Time
	every     time.Duration
	pruned    prometheus.Counter
	failures  prometheus.Counter
	panics    *telemetry.JobPanics
}

// New builds a Sweeper. retention must be positive; registerer and logger may be nil.
func New(history resource.HostFactsHistoryRepository, retention time.Duration, registerer prometheus.Registerer, logger *slog.Logger) (*Sweeper, error) {
	if history == nil || retention <= 0 {
		return nil, errors.New("fact history retention needs a store and a positive retention")
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Sweeper{history: history, retention: retention, logger: logger, now: time.Now, every: interval,
		pruned: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "facts_history_pruned_total",
			Help: "Host fact history entries removed by retention."}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "facts_history_prune_failures_total",
			Help: "Host fact history sweeps that failed."}),
		panics: telemetry.NewJobPanics(registerer, logger, "facts-history")}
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
	cutoff := s.now().Add(-s.retention)
	for {
		n, err := s.history.PruneHostFactsHistory(ctx, cutoff, batch)
		if err != nil {
			return err
		}
		s.pruned.Add(float64(n))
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
			s.logger.Error("fact history sweep failed", "error", err)
		}
		timer.Reset(s.every)
	}
}
