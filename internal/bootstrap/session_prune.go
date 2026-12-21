package bootstrap

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/jobs/factshistory"
	"github.com/machinarchy/machinarchy/internal/jobs/outputretention"
	"github.com/machinarchy/machinarchy/internal/jobs/sessionprune"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/store"
)

// newSweepers builds the periodic clean-up jobs: run output and fact history
// retention (each off when its retention is 0) and the prune of long-ended
// login sessions of all users.
func (r *Runtime) newSweepers(cfg bootconfig.Config, stores *store.Stores, metrics prometheus.Registerer) (err error) {
	if cfg.RunOutputRetention > 0 {
		if r.outputSweeper, err = outputretention.New(stores.Operations, cfg.RunOutputRetention, metrics, componentLogger("output-retention")); err != nil {
			return fmt.Errorf("run output retention: %w", err)
		}
	}
	if cfg.FactsHistoryRetention > 0 {
		if r.factsHistorySweeper, err = factshistory.New(stores.Operations, cfg.FactsHistoryRetention, metrics, componentLogger("facts-history")); err != nil {
			return fmt.Errorf("fact history retention: %w", err)
		}
	}
	if pruner, ok := stores.Sessions.(domain.SessionPruner); ok {
		if r.sessionPruner, err = sessionprune.New(pruner, metrics, componentLogger("session-prune")); err != nil {
			return fmt.Errorf("session prune: %w", err)
		}
	}
	return nil
}
