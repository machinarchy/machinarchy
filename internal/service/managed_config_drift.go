package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	ListConfigWorkspaces(ctx context.Context, after domain.WorkspaceID, limit int) ([]domain.WorkspaceID, error)
	ListConfigAssignmentsDueForCheck(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error)
	ListConfigAssignmentsWithEvents(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error)
}

// DriftCheckSource finds what is due, from the history of this service.
func (s *ConfigDriftService) DriftCheckSource() (DriftCheckAssignments, error) {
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
func (s *ConfigDriftService) CheckConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigReconciliation, error) {
	if s.reconciliations == nil || s.configurations == nil {
		return nil, ErrNoDriftChecks
	}
	if assignment == nil || (assignment.Mode != resource.ModeDetect && assignment.Mode != resource.ModeEnforce) {
		return nil, domain.ErrInvalidInput
	}
	plan, err := s.planService.planAssignment(ctx, assignment, resource.ActorRef{})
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

// CheckTriggeredConfigAssignment checks the assignment before its interval when
// something happened since its latest check (vision F5): the assignment
// changed, or a Host it matches had an event. It returns nil with no error when
// neither holds, and otherwise what CheckConfigAssignment returns. Any number
// of events between two checks lead to one check; the caller holds the cooldown.
func (s *ConfigDriftService) CheckTriggeredConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, now time.Time) (*resource.ConfigReconciliation, error) {
	if s.reconciliations == nil || s.configurations == nil {
		return nil, ErrNoDriftChecks
	}
	if assignment == nil {
		return nil, domain.ErrInvalidInput
	}
	history, err := s.reconciliations.ListConfigReconciliations(ctx, assignment.WorkspaceID, assignment.ID, 1)
	if err != nil || len(history) == 0 {
		return nil, err
	}
	last := history[0].StartedAt
	if !assignment.UpdatedAt.After(last) {
		matched, err := s.matchesAnyHost(ctx, assignment, last)
		if err != nil || !matched {
			return nil, err
		}
	}
	return s.CheckConfigAssignment(ctx, assignment, now)
}

// matchesAnyHost reports whether the assignment matches a Host with an event
// after since. A rule that cannot be resolved matches none: the check at the
// interval records why.
func (s *ConfigDriftService) matchesAnyHost(ctx context.Context, assignment *resource.ConfigAssignment, since time.Time) (bool, error) {
	ids, err := s.reconciliations.ListConfigHostEvents(ctx, assignment.WorkspaceID, since)
	if err != nil || len(ids) == 0 {
		return false, err
	}
	set, err := s.targets.resolveTargets(ctx, assignment.WorkspaceID, assignment.Targets)
	if errors.Is(err, domain.ErrInvalidInput) || errors.Is(err, resource.ErrInvalidResource) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(set.Matched, func(host resource.Host) bool { return slices.Contains(ids, host.Metadata.ID) }), nil
}
