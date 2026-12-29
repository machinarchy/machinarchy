package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/jobs/factshistory"
	"github.com/machinarchy/machinarchy/internal/jobs/joinforget"
	"github.com/machinarchy/machinarchy/internal/jobs/outputretention"
	"github.com/machinarchy/machinarchy/internal/jobs/sessionprune"
	"github.com/machinarchy/machinarchy/internal/jobs/workretention"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/store"
)

// newSweepers builds the periodic clean-up jobs: the retention of run output,
// finished work and fact history (each off when its retention is 0) and the prune of long-ended
// login sessions and tokens, old failed logins and what a prune of the audit trail left.
func (r *Runtime) newSweepers(ctx context.Context, cfg bootconfig.Config, stores *store.Stores, metrics prometheus.Registerer) (err error) {
	outputRetention, err := runOutputRetention(ctx, cfg, stores)
	if err != nil {
		return err
	}
	if outputRetention > 0 {
		if r.outputSweeper, err = outputretention.New(stores.Operations, outputRetention, metrics, componentLogger("output-retention")); err != nil {
			return fmt.Errorf("run output retention: %w", err)
		}
	}
	ages := workretention.Ages(cfg.WorkRetention)
	if deleter, ok := stores.ResourceHosts.(resource.WorkDeleter); ok && ages.Any() {
		leases := stores.ResourceLeases
		if stores.Engine() == store.EngineSQLite {
			leases = nil
		}
		if r.workSweeper, err = workretention.New(deleter, leases, ages, metrics, componentLogger("work-retention")); err != nil {
			return fmt.Errorf("work retention: %w", err)
		}
	}
	if cfg.FactsHistoryRetention > 0 {
		if r.factsHistorySweeper, err = factshistory.New(stores.Operations, cfg.FactsHistoryRetention, metrics, componentLogger("facts-history")); err != nil {
			return fmt.Errorf("fact history retention: %w", err)
		}
	}
	var ended sessionprune.Stores
	ended.EnrollmentTokens = stores.Agents
	var prunes [4]bool
	ended.Sessions, prunes[0] = stores.Sessions.(domain.SessionPruner)
	ended.Logins, prunes[1] = stores.LoginThrottle.(domain.LoginFailurePruner)
	ended.Audit, prunes[2] = stores.Audit.(domain.PrunedAuditRemover)
	ended.APITokens, prunes[3] = stores.Access.(domain.APITokenPruner)
	if !slices.Contains(prunes[:], false) {
		if r.sessionPruner, err = sessionprune.New(ended, metrics, componentLogger("session-prune")); err != nil {
			return fmt.Errorf("session prune: %w", err)
		}
	}
	// Forgetting hosts is asked for per join token; without one it finds nothing.
	if r.joinForgetter, err = joinforget.New(joinforget.Stores{Joined: stores.Agents, Hosts: stores.ResourceHosts,
		InOneStep: stores.InOneStep}, metrics, componentLogger("join-forget")); err != nil {
		return fmt.Errorf("forget silent hosts: %w", err)
	}
	return nil
}

// runOutputRetention is the configured age, or, when none is given, the default
// this database got when it was created. One from before has none and keeps its
// output (ADR-119).
func runOutputRetention(ctx context.Context, cfg bootconfig.Config, stores *store.Stores) (time.Duration, error) {
	if cfg.RunOutputRetentionSet {
		return cfg.RunOutputRetention, nil
	}
	value, err := stores.DatabaseDefault(ctx, store.DefaultRunOutputRetention)
	if err != nil || value == "" {
		return 0, err
	}
	retention, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("run output retention of this database: %w", err)
	}
	slog.Info("run output is cleared after the default age of a new database", "retention", retention)
	return retention, nil
}
