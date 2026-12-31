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
)

// ApprovalReason is one reason for a run to wait for a second person.
type ApprovalReason struct {
	Code     string `json:"code" enums:"program,program_unknown,hosts,root,asked"`
	Program  string `json:"program,omitempty"`
	MoreThan int    `json:"moreThan,omitempty"`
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
	// NeedsApproval is true when a rule holds the run, for Reasons.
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
