// Package outputretention clears the stored output of old finished runs
// (ADR-066). History (state, exit codes, audit events) is kept.
package outputretention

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
	// batch bounds the Operations handled per call so a first sweep over a
	// large backlog never holds the database for long.
	batch    = 100
	interval = 10 * time.Minute
)

// Sweeper periodically expires run output older than the retention. It is
// idempotent, so several replicas may run it.
type Sweeper struct {
	expirer   resource.OutputExpirer
	retention time.Duration
	logger    *slog.Logger
	now       func() time.Time
	every     time.Duration
	swept     prometheus.Counter
	failures  prometheus.Counter
	panics    *telemetry.JobPanics
}

// New builds a Sweeper. retention must be positive; registerer and logger may be nil.
func New(expirer resource.OutputExpirer, retention time.Duration, registerer prometheus.Registerer, logger *slog.Logger) (*Sweeper, error) {
	if expirer == nil || retention <= 0 {
		return nil, errors.New("run output retention needs a store and a positive retention")
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Sweeper{expirer: expirer, retention: retention, logger: logger, now: time.Now, every: interval,
		swept: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "run_output_swept_total",
			Help: "Run targets whose stored output was cleared by retention."}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "run_output_sweep_failures_total",
			Help: "Run output retention sweeps that failed."}),
		panics: telemetry.NewJobPanics(registerer, logger, "output-retention")}
	telemetry.MustRegister(registerer, s.swept, s.failures)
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
		result, err := s.expirer.ExpireOperationOutput(ctx, cutoff, batch)
		s.swept.Add(float64(result.Targets))
		if result.Targets > 0 {
			s.logger.Info("run output expired", "operations", result.Operations, "targets", result.Targets)
		}
		if err != nil {
			return err
		}
		if result.Examined < batch {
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
			s.logger.Error("run output retention sweep failed", "error", err)
		}
		timer.Reset(s.every)
	}
}
