package resource

import "time"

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
