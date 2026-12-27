package resource

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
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
	ReconciliationID ID                 `json:"reconciliationId"`
	WorkspaceID      domain.WorkspaceID `json:"workspaceId"`
	AssignmentID     ID                 `json:"assignmentId"`
	HandledAt        time.Time          `json:"handledAt"`
	Outcome          string             `json:"outcome"`
	Message          string             `json:"message,omitempty"`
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
	// SuspendedAt and SuspendedReason are set once the item drifted again with
	// no attempt left: enforcement of it stopped, and the reason says so. They
	// end with the row (a changed assignment version, or a calm period).
	SuspendedAt     time.Time
	SuspendedReason string
}

// ConfigEnforcementKey names an attempt row.
type ConfigEnforcementKey struct {
	HostID ID
	ItemID string
}

// ConfigStandingApproval is the acceptance by an owner, other than the last
// editor, of an enforce assignment as it was (ADR-078 §3). It holds only while
// the assignment version, the document hash and maxTargets are the ones named;
// a change to any of them needs a new approval. For Hosts in protected
// environments it names the exact Hosts the owner was shown.
type ConfigStandingApproval struct {
	AssignmentID      ID                 `json:"assignmentId"`
	WorkspaceID       domain.WorkspaceID `json:"workspaceId"`
	AssignmentVersion uint64             `json:"assignmentVersion"`
	DocumentSHA256    string             `json:"documentSha256"`
	MaxTargets        int                `json:"maxTargets"`
	ProtectedHosts    []ID               `json:"protectedHosts,omitempty"`
	ApprovedBy        int                `json:"approvedBy"`
	ApprovedAt        time.Time          `json:"approvedAt"`
	// ConfirmedNote is set when the only owner confirmed it with a fresh code
	// (ADR-123 §6), and says why they could. Nobody approved it then.
	ConfirmedNote string `json:"confirmedNote,omitempty"`
}

// Validate checks an approval before it is stored.
func (a *ConfigStandingApproval) Validate() error {
	if a == nil || a.AssignmentID.Validate() != nil || a.WorkspaceID <= 0 || a.AssignmentVersion == 0 || a.DocumentSHA256 == "" ||
		a.MaxTargets <= 0 || a.ApprovedBy <= 0 || a.ApprovedAt.IsZero() {
		return fmt.Errorf("%w: invalid config standing approval", ErrInvalidResource)
	}
	for _, id := range a.ProtectedHosts {
		if id.Validate() != nil {
			return fmt.Errorf("%w: invalid config standing approval", ErrInvalidResource)
		}
	}
	return nil
}

// Covers reports whether the approval still applies to the assignment as it is.
func (a *ConfigStandingApproval) Covers(assignment *ConfigAssignment, documentSHA256 string) bool {
	return a != nil && a.AssignmentID == assignment.ID && a.AssignmentVersion == assignment.ResourceVersion &&
		a.DocumentSHA256 == documentSHA256 && a.MaxTargets == assignment.MaxTargets
}

// ErrEnforceSelfApproval refuses the approval of enforcement by the person who
// last changed the assignment.
var ErrEnforceSelfApproval = errors.New("the person who last changed an assignment cannot approve its enforcement")

// ErrConfigStandingApprovalNotFound: the assignment has no standing approval.
var ErrConfigStandingApprovalNotFound = errors.New("config standing approval not found")

// ConfigStandingApprovalRepository stores standing approvals, one per assignment.
type ConfigStandingApprovalRepository interface {
	// GetConfigStandingApproval returns the approval or ErrConfigStandingApprovalNotFound.
	GetConfigStandingApproval(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID ID) (*ConfigStandingApproval, error)
	// SaveConfigStandingApproval replaces the assignment's approval, audited.
	// The assignment must still be at approval.AssignmentVersion, else ErrConflict.
	SaveConfigStandingApproval(ctx context.Context, approval *ConfigStandingApproval) error
}

// ConfigEnforcementRepository stores what enforcement did.
type ConfigEnforcementRepository interface {
	// ListConfigChecksToEnforce returns checks of enforce assignments started at
	// or after cutoff that were not handled, by ID after the given one.
	ListConfigChecksToEnforce(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after ID, limit int) ([]ConfigReconciliation, error)
	// ListConfigEnforcementAttempts returns the attempts of an assignment.
	ListConfigEnforcementAttempts(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID ID) ([]ConfigEnforcementAttempt, error)
	// RecordConfigEnforcement stores the record, upserts the attempts and
	// deletes the cleared ones in one transaction. A check already handled is
	// ErrConflict, and nothing is written.
	RecordConfigEnforcement(ctx context.Context, record *ConfigEnforcement, attempts []ConfigEnforcementAttempt, cleared []ConfigEnforcementKey) error
}
