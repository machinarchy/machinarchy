package resource

import (
	"context"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// What a drift check found, recorded once it ended (ADR-119 §1), so that
// retention opens no sealed output.
const (
	// FindingClean: every item on every Host was compliant.
	FindingClean = "clean"
	// FindingFound: a Host drifted or could not be observed.
	FindingFound = "found"
	// FindingRefused: the check made no plan.
	FindingRefused = "refused"
)

// WorkKind is a group of finished work that is found and deleted the same way.
type WorkKind string

const (
	// WorkWorkflowRuns are ended workflow runs, with their Operations. An
	// Operation that applied a plan stays until the plan goes.
	WorkWorkflowRuns WorkKind = "workflow_runs"
	// WorkPlans are plans with their check, applies and rollouts, except quiet
	// checks.
	WorkPlans WorkKind = "plans"
	// WorkPlanHistory are applied plans of deleted assignments.
	WorkPlanHistory WorkKind = "plan_history"
	// WorkQuietChecks are drift checks that found nothing, and refused ones.
	WorkQuietChecks WorkKind = "quiet_checks"
	// WorkRuns are Operations that belong to none of the above.
	WorkRuns WorkKind = "runs"
)

// WorkCursor is a place in the work of one kind, ordered by age. The zero
// value is before the oldest.
type WorkCursor struct{ At, ID string }

// WorkDeletion is what one batch did.
type WorkDeletion struct {
	// Next is where the following batch starts; Done means nothing older than
	// the cutoff is left behind it.
	Next WorkCursor
	Done bool

	Operations, Plans, Checks, WorkflowRuns int
}

// Total counts everything the batch deleted.
func (d WorkDeletion) Total() int { return d.Operations + d.Plans + d.Checks + d.WorkflowRuns }

// WorkDeleter deletes finished work (ADR-119). Nothing unfinished is deleted,
// nor the latest check that ended of an assignment or a newer one, the latest
// finished apply of an assignment, or the latest ended run of a schedule.
type WorkDeleter interface {
	// DeleteFinishedWork deletes up to limit things of the kind that ended
	// before cutoff, with all that belongs to each in the same transaction,
	// and records one audit event per workspace.
	DeleteFinishedWork(ctx context.Context, kind WorkKind, cutoff time.Time, after WorkCursor, limit int) (WorkDeletion, error)
}

// ConfigFindingRepository records what drift checks found.
type ConfigFindingRepository interface {
	// ListConfigChecksToSettle returns ended checks without a finding that
	// started at or after since, oldest first.
	ListConfigChecksToSettle(ctx context.Context, workspaceID domain.WorkspaceID, since time.Time, limit int) ([]ConfigReconciliation, error)
	// RecordConfigFinding stores FindingClean or FindingFound of an ended
	// check, once.
	RecordConfigFinding(ctx context.Context, workspaceID domain.WorkspaceID, id ID, finding string) error
}
