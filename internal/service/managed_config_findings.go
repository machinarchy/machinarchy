package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const (
	// settleWindow is how far back ended checks are looked at. An older one
	// without a finding, such as one from before findings were recorded,
	// counts as having found something (ADR-119 §1).
	settleWindow = 48 * time.Hour
	// settleChecksPerStep bounds the checks one step opens. It is above the
	// number of checks a step starts, so a backlog shrinks.
	settleChecksPerStep = 50
)

// SettleConfigChecks records what the ended checks of a workspace found.
// Retention reads that instead of the sealed output.
func (s *ConfigDriftService) SettleConfigChecks(ctx context.Context, workspaceID domain.WorkspaceID, now time.Time) error {
	if s.findings == nil {
		return ErrNoDriftChecks
	}
	checks, err := s.findings.ListConfigChecksToSettle(ctx, workspaceID, now.Add(-settleWindow), settleChecksPerStep)
	if err != nil {
		return err
	}
	var failed error
	for _, check := range checks {
		finding, err := s.checkFinding(ctx, check)
		if ctx.Err() != nil {
			return errors.Join(failed, ctx.Err())
		}
		if err != nil {
			// It is recorded as found: kept longer, and not read again.
			failed = errors.Join(failed, fmt.Errorf("read check %s: %w", check.ID, err))
			finding = resource.FindingFound
		}
		if err := s.findings.RecordConfigFinding(ctx, workspaceID, check.ID, finding); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

// checkFinding is clean only when every item of every Host was seen to match.
func (s *ConfigDriftService) checkFinding(ctx context.Context, check resource.ConfigReconciliation) (string, error) {
	plan, err := s.configurations.GetConfigPlan(ctx, check.WorkspaceID, check.PlanID)
	if err != nil {
		return "", err
	}
	view, err := s.reader.configPlanView(ctx, plan, false)
	if err != nil {
		return "", err
	}
	if view.State == ConfigPlanExpired || len(view.Hosts) == 0 {
		return resource.FindingFound, nil
	}
	for _, host := range view.Hosts {
		if classifyDriftHost(host).State != DriftCompliant {
			return resource.FindingFound, nil
		}
	}
	return resource.FindingClean, nil
}
