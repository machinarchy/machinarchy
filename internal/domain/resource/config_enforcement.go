package resource

import (
	"context"
	"fmt"
	"time"
)

// Enforcement of an assignment in enforce mode (vision F2, ADR-078 §4). After a
// drift check completes, the Control Manager applies the items it found
// drifted, at most MaxEnforceAttempts times per Host and item, waiting longer
// after each. Each check is handled once; the decision is recorded.

// MaxEnforceAttempts is how many times one item on one Host is applied before
// enforcement stops for it until the assignment changes.
const MaxEnforceAttempts = 3

// Outcomes of handling one completed check of an enforce assignment.
const (
	// EnforceApplying: an apply of the drifted items was requested.
	EnforceApplying = "applying"
	// EnforceClean: nothing was drifted, or no drifted item may be applied now
	// (waiting out a backoff, or stopped at the attempt cap).
	EnforceClean = "nothing_to_apply"
	// EnforceHeld: enforcement did not act; Message says why. A held check never
	// changes a Host.
	EnforceHeld = "held"
	// EnforceSkipped: the check was not enforced because it was refused,
	// superseded or no longer matches the assignment.
	EnforceSkipped = "skipped"
)

// EnforceResult is what handling one check did.
type EnforceResult struct {
	Outcome string
	Message string
	// Operations is how many config.apply Operations were requested.
	Operations int
}

// ConfigEnforcement records that a check was handled.
type ConfigEnforcement struct {
	ReconciliationID ID        `json:"reconciliationId"`
	WorkspaceID      int       `json:"workspaceId"`
	AssignmentID     ID        `json:"assignmentId"`
	HandledAt        time.Time `json:"handledAt"`
	Outcome          string    `json:"outcome"`
	Message          string    `json:"message,omitempty"`
}

// Validate checks an enforcement record before it is stored.
func (e *ConfigEnforcement) Validate() error {
	if e == nil || e.ReconciliationID.Validate() != nil || e.WorkspaceID <= 0 || e.AssignmentID.Validate() != nil || e.HandledAt.IsZero() {
		return fmt.Errorf("%w: invalid config enforcement", ErrInvalidResource)
	}
	switch e.Outcome {
	case EnforceApplying, EnforceClean, EnforceHeld, EnforceSkipped:
	default:
		return fmt.Errorf("%w: invalid config enforcement outcome", ErrInvalidResource)
	}
	if len(e.Message) > MaxReconciliationMessage {
		e.Message = e.Message[:MaxReconciliationMessage]
	}
	return nil
}

// ConfigEnforcementAttempt counts the applies of one item on one Host for one
// version of an assignment.
type ConfigEnforcementAttempt struct {
	AssignmentID      ID
	AssignmentVersion uint64
	HostID            ID
	ItemID            string
	Attempts          int
	LastAttemptAt     time.Time
}

// ConfigEnforcementKey names an attempt row.
type ConfigEnforcementKey struct {
	HostID ID
	ItemID string
}

// ConfigEnforcementRepository stores what enforcement did.
type ConfigEnforcementRepository interface {
	// ListConfigChecksToEnforce returns checks of enforce assignments started at
	// or after cutoff that were not handled, by ID after the given one.
	ListConfigChecksToEnforce(ctx context.Context, workspaceID int, cutoff time.Time, after ID, limit int) ([]ConfigReconciliation, error)
	// ListConfigEnforcementAttempts returns the attempts of an assignment.
	ListConfigEnforcementAttempts(ctx context.Context, workspaceID int, assignmentID ID) ([]ConfigEnforcementAttempt, error)
	// RecordConfigEnforcement stores the record, upserts the attempts and
	// deletes the cleared ones in one transaction. A check already handled is
	// ErrConflict, and nothing is written.
	RecordConfigEnforcement(ctx context.Context, record *ConfigEnforcement, attempts []ConfigEnforcementAttempt, cleared []ConfigEnforcementKey) error
}
