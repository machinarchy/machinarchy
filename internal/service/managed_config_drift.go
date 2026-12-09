package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Drift checks (vision F1). The Control Manager re-observes the Hosts an
// assignment in detect or enforce mode matches, on its own: a check is an ordinary plan
// with no creator, and so changes no Host. Each check is recorded in the
// reconciliation history of the assignment.

// ErrNoDriftChecks: this server stores no reconciliation history.
var ErrNoDriftChecks = fmt.Errorf("%w: this server stores no reconciliation history", domain.ErrInvalidInput)

// DriftCheckAssignments lists the assignments whose check is due, with the
// workspaces that have any.
type DriftCheckAssignments interface {
	ListConfigWorkspaces(ctx context.Context, after int, limit int) ([]int, error)
	ListConfigAssignmentsDueForCheck(ctx context.Context, workspaceID int, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error)
}

// DriftCheckSource finds what is due, from the history of this service.
func (s *ManagedResourceService) DriftCheckSource() (DriftCheckAssignments, error) {
	if s.reconciliations == nil || s.configurations == nil {
		return nil, ErrNoDriftChecks
	}
	return s.reconciliations, nil
}

// CheckConfigAssignment makes one drift check of the assignment at now. It
// returns the history entry it recorded, or nil with no error when nothing was
// done: a plan of the assignment is still running, or the assignment changed
// while it was checked. Both are tried again at the next step, so a check is
// never lost and never duplicated. A rule that cannot be planned (no Hosts,
// more than maxTargets, a deleted revision) is recorded as refused, so the next
// check is after the interval. Any other failure is returned and retried.
func (s *ManagedResourceService) CheckConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigReconciliation, error) {
	if s.reconciliations == nil || s.configurations == nil {
		return nil, ErrNoDriftChecks
	}
	if assignment == nil || (assignment.Mode != resource.ModeDetect && assignment.Mode != resource.ModeEnforce) {
		return nil, domain.ErrInvalidInput
	}
	plan, err := s.planAssignment(ctx, assignment, resource.ActorRef{})
	var entry *resource.ConfigReconciliation
	switch {
	case err == nil:
		entry, err = resource.NewConfigReconciliation(assignment, plan, "", now)
	case errors.Is(err, resource.ErrConfigPlanInProgress), errors.Is(err, resource.ErrConflict):
		return nil, nil
	case errors.Is(err, domain.ErrInvalidInput), errors.Is(err, resource.ErrInvalidResource),
		errors.Is(err, resource.ErrConfigurationNotFound), errors.Is(err, resource.ErrConfigurationRevisionNotFound):
		entry, err = resource.NewConfigReconciliation(assignment, nil, err.Error(), now)
	}
	if err != nil {
		return nil, err
	}
	if err := s.reconciliations.RecordConfigReconciliation(ctx, entry); err != nil {
		return nil, err
	}
	return entry, nil
}
