package resource

import "time"

// A rollout that needs approval and has a canary is approved in two stages:
// the canary when it is created, the other Hosts once the canary has succeeded
// and passed its gate (ADR-087).

// The stages a decision names.
const (
	RolloutStageFirst  = 1
	RolloutStageSecond = 2
)

// WaitingApproval returns the approval a rollout waits for and its stage, nil
// and 0 when it waits for none.
func (r *ConfigRollout) WaitingApproval() (*OperationApproval, int) {
	switch {
	case r.State != RolloutPendingApproval:
		return nil, 0
	case r.SecondApproval != nil:
		return r.SecondApproval, RolloutStageSecond
	case r.Approval != nil:
		return r.Approval, RolloutStageFirst
	}
	return nil, 0
}

// CoveringApproval returns the approval that must hold for the rollout to send
// anything now: the first up to the canary's gate, and the second once it has
// been asked for.
func (r *ConfigRollout) CoveringApproval() *OperationApproval {
	if r.TwoStages && (r.SecondApproval != nil || r.ReleasedBatch > 1) {
		return r.SecondApproval
	}
	return r.Approval
}

// NeedsSecondApproval reports that the next release needs a second approval
// which has not been asked for. The caller has seen the canary finish without a
// failure.
func (r *ConfigRollout) NeedsSecondApproval() bool {
	return r.TwoStages && r.SecondApproval == nil && r.ReleasedBatch == 1 && !r.AwaitsGate()
}

// RequireSecondApproval holds a running rollout after its canary until someone
// decides, at the latest at expires.
func (r *ConfigRollout) RequireSecondApproval(expires time.Time) error {
	if r.State != RolloutRunning || !r.NeedsSecondApproval() || expires.IsZero() {
		return ErrInvalidTransition
	}
	r.State, r.Reason = RolloutPendingApproval, "the canary finished; the other Hosts need a second approval"
	r.SecondApproval = &OperationApproval{ExpiresAt: expires.UTC()}
	return nil
}
