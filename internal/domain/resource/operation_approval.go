package resource

import (
	"slices"
	"time"
)

// Why a run waits for a second person.
const (
	// ApprovalForProgram: Program is on the list of programs that need approval.
	ApprovalForProgram = "program"
	// ApprovalForHiddenProgram: there is such a list, and what the command
	// starts cannot be told.
	ApprovalForHiddenProgram = "program_unknown"
	// ApprovalForHosts: it runs on more hosts than MoreThan.
	ApprovalForHosts = "hosts"
	// ApprovalForRoot: the task gives root on the hosts.
	ApprovalForRoot = "root"
	// ApprovalAsked: whoever started it asked for approval by choice.
	ApprovalAsked = "asked"
	// ApprovalForRole: whoever started it may not run commands in Environments.
	// It is worked out when a waiting run is shown, never stored (ADR-139 §5).
	ApprovalForRole = "role"
)

// ApprovalReason is one reason for a run to wait for a second person.
type ApprovalReason struct {
	Code     string `json:"code" enums:"program,program_unknown,hosts,root,asked,role"`
	Program  string `json:"program,omitempty"`
	MoreThan int    `json:"moreThan,omitempty"`
	// Environments are those where the author may not run commands now. An
	// approval names them (roleMissingIn).
	Environments []string `json:"environments,omitempty"`
}

// AskedByChoice says that whoever started the run asked for approval, whatever
// the rules say.
func AskedByChoice(reasons []ApprovalReason) bool {
	return slices.ContainsFunc(reasons, func(r ApprovalReason) bool { return r.Code == ApprovalAsked })
}

// Who can let a run go on.
const (
	// ApproverOther: an owner other than whoever starts the run.
	ApproverOther = "other"
	// ApproverSelf: only whoever starts it, who is the only owner and confirms
	// it with a fresh code (ADR-123 §6).
	ApproverSelf = "self"
	// ApproverNobody: the run would wait until its time is over.
	ApproverNobody = "nobody"
)

// RunForecast says what would happen to a run if it was sent now. The
// submission decides again.
type RunForecast struct {
	// Allowed is false when the execution policy refuses the program; Refusal
	// says why, and the rest is empty.
	Allowed bool   `json:"allowed"`
	Refusal string `json:"refusal,omitempty"`
	// NeedsApproval is true when a rule holds the run, for Reasons, or when the
	// caller may not run it there and can only ask for it. The one reason is then
	// "role": a rule is not named to them.
	NeedsApproval bool             `json:"needsApproval"`
	Reasons       []ApprovalReason `json:"reasons,omitempty"`
	// Approver is who could let it go on. Only with "other" can a run ask for
	// approval by choice.
	Approver string `json:"approver,omitempty" enums:"other,self,nobody"`
	// WaitSeconds is how long a held run waits before it is cancelled.
	WaitSeconds int `json:"waitSeconds,omitempty"`
}

// Released reports that the change may go on: another owner approved it, or the
// only owner confirmed it.
func (a *OperationApproval) Released() bool {
	return a != nil && (a.Decision == ApprovalApproved || a.Decision == ApprovalConfirmed)
}

// Release records that by let the change go on. note is empty for an approval,
// and says of a confirmation why it was theirs to make.
func (a *OperationApproval) Release(by int, now time.Time, note string) {
	at := now.UTC()
	a.Decision, a.DecidedByUserID, a.DecidedAt, a.Note = ApprovalApproved, by, &at, note
	if note != "" {
		a.Decision = ApprovalConfirmed
	}
}

// Approve releases a pending run to the queue.
func (o *Operation) Approve(by int, now time.Time) error { return o.Release(by, now, "") }

// Release is Approve, or with a note a confirmation (OperationApproval.Release).
func (o *Operation) Release(by int, now time.Time, note string) error {
	if o == nil || o.Status.State != OperationPendingApproval || o.Status.Approval == nil {
		return ErrNotPendingApproval
	}
	o.Status.Approval.Release(by, now, note)
	o.Status.State = OperationQueued
	o.Revision++
	return nil
}

// RequireApproval holds a new Operation until an owner other than its
// initiator approves it before expires (ADR-066).
func (o *Operation) RequireApproval(expires time.Time) error {
	if o == nil || o.Status.State != OperationQueued || o.Status.Approval != nil || expires.IsZero() {
		return ErrInvalidTransition
	}
	o.Status.State = OperationPendingApproval
	o.Status.Approval = &OperationApproval{ExpiresAt: expires.UTC()}
	return o.Validate()
}

// ApprovedBySecondPerson says someone other than the initiator approved the run.
// A confirmation by the only owner is no such approval, whoever asked.
func (o *Operation) ApprovedBySecondPerson() bool {
	approval := o.Status.Approval
	return approval != nil && approval.Decision == ApprovalApproved && approval.DecidedByUserID > 0 &&
		approval.DecidedByUserID != o.CreatedBy.UserID
}

// Reject cancels a pending run; nothing has run.
func (o *Operation) Reject(by int, now time.Time) error {
	if err := o.decide(by, now, ApprovalRejected); err != nil {
		return err
	}
	o.cancelUnstarted(now)
	return nil
}

// ExpireApproval cancels a pending run whose window closed.
func (o *Operation) ExpireApproval(now time.Time) error {
	if err := o.decide(0, now, ApprovalExpired); err != nil {
		return err
	}
	o.cancelUnstarted(now)
	return nil
}

func (o *Operation) decide(by int, now time.Time, decision string) error {
	if o == nil || o.Status.State != OperationPendingApproval || o.Status.Approval == nil {
		return ErrNotPendingApproval
	}
	decided := now.UTC()
	o.Status.Approval.Decision, o.Status.Approval.DecidedByUserID, o.Status.Approval.DecidedAt = decision, by, &decided
	return nil
}

func (o *Operation) cancelUnstarted(now time.Time) {
	o.Status.State = OperationCancelled
	finished := now.UTC()
	o.FinishedAt = &finished
	for i := range o.Status.Targets {
		if o.Status.Targets[i].State == TargetPending {
			o.Status.Targets[i].State = TargetCancelled
		}
	}
	o.Revision++
}
