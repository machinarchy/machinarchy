package resource

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Outcomes of one drift check of a config assignment (vision F1). A check only
// observes: it never changes a Host.
const (
	// ReconcileObserving: a plan observes the matched Hosts; its results are
	// those of the plan's Operations.
	ReconcileObserving = "observing"
	// ReconcileRefused: no plan could be made, for the reason in Message. The
	// next check is after the interval, so a refusal never loops.
	ReconcileRefused = "refused"
)

// MaxReconciliationMessage bounds the stored reason of a refused check.
const MaxReconciliationMessage = 300

// ConfigReconciliation is one entry of the reconciliation history of a config
// assignment: one drift check, made by the Control Manager on its own.
type ConfigReconciliation struct {
	ID                ID                 `json:"id"`
	WorkspaceID       domain.WorkspaceID `json:"workspaceId"`
	AssignmentID      ID                 `json:"assignmentId"`
	AssignmentVersion uint64             `json:"assignmentVersion"`
	// PlanID is the plan the check requested. Empty when it was refused.
	PlanID    ID        `json:"planId,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	Outcome   string    `json:"outcome"`
	// Message says why a check was refused. It holds no item content.
	Message string `json:"message,omitempty"`
}

// NewConfigReconciliation builds an entry; the plan is empty for a refusal.
func NewConfigReconciliation(assignment *ConfigAssignment, plan *ConfigPlan, refusal string, now time.Time) (*ConfigReconciliation, error) {
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	entry := &ConfigReconciliation{ID: id, WorkspaceID: assignment.WorkspaceID, AssignmentID: assignment.ID,
		AssignmentVersion: assignment.ResourceVersion, StartedAt: now.UTC()}
	if plan != nil {
		entry.PlanID, entry.Outcome = plan.ID, ReconcileObserving
		return entry, nil
	}
	if len(refusal) > MaxReconciliationMessage {
		refusal = refusal[:MaxReconciliationMessage]
	}
	entry.Outcome, entry.Message = ReconcileRefused, refusal
	return entry, nil
}

// Validate checks an entry before it is stored.
func (r *ConfigReconciliation) Validate() error {
	if r == nil || r.ID.Validate() != nil || r.WorkspaceID <= 0 || r.AssignmentID.Validate() != nil || r.StartedAt.IsZero() {
		return fmt.Errorf("%w: invalid config reconciliation", ErrInvalidResource)
	}
	switch {
	case r.Outcome == ReconcileObserving && r.PlanID.Validate() == nil:
	case r.Outcome == ReconcileRefused && r.PlanID == "" && r.Message != "":
	default:
		return fmt.Errorf("%w: invalid config reconciliation outcome", ErrInvalidResource)
	}
	return nil
}

// ConfigReconciliationRepository stores the reconciliation history of config
// assignments and finds the assignments whose check is due.
type ConfigReconciliationRepository interface {
	// RecordConfigReconciliation stores one check.
	RecordConfigReconciliation(ctx context.Context, entry *ConfigReconciliation) error
	// ListConfigReconciliations returns the checks of an assignment, newest first.
	ListConfigReconciliations(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID ID, limit int) ([]ConfigReconciliation, error)
	// ListConfigWorkspaces returns the IDs of workspaces with config
	// assignments, ascending, after the given ID.
	ListConfigWorkspaces(ctx context.Context, after domain.WorkspaceID, limit int) ([]domain.WorkspaceID, error)
	// ListConfigAssignmentsDueForCheck returns assignments in detect or enforce mode with
	// no check started at or after cutoff, ordered by ID after the given one.
	ListConfigAssignmentsDueForCheck(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after ID, limit int) ([]ConfigAssignment, error)
	// ListConfigAssignmentsWithEvents returns assignments in detect or enforce
	// mode whose latest check started at or before cutoff and that changed
	// since, or whose workspace had a Host event since, ordered by ID after the
	// given one. Whether such a Host matches the assignment is not decided here.
	ListConfigAssignmentsWithEvents(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after ID, limit int) ([]ConfigAssignment, error)
	// ListConfigHostEvents returns the Hosts of the workspace with an event
	// after since: an agent bound or reconnected, or changed facts.
	ListConfigHostEvents(ctx context.Context, workspaceID domain.WorkspaceID, since time.Time) ([]ID, error)
}
