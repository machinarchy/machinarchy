package resource

import (
	"context"
	"slices"
	"time"
)

// Host probes (ADR-074 §4). The Host controller asks a Prober to check a
// Host; the check runs outside the controller step and its result comes back
// through the ProbeSink.

// Condition reasons of Hosts whose check has not reported (ADR-064: reason
// names are public and only added).
const (
	ReasonProbePending = "ProbePending"
	ReasonProbeOverdue = "ProbeOverdue"
)

// ReasonSSHVerified is the Ready reason of a Host whose last SSH check passed.
const ReasonSSHVerified = "SSHVerified"

// ProbeRequest asks for one check of a Host. Urgent marks a new or changed
// Host, checked before periodic re-checks.
type ProbeRequest struct {
	Key    HostKey
	Urgent bool
}

// Prober checks Hosts. Requests coalesce per Host. It does not block and
// reports false when its queue is full.
type Prober interface {
	RequestProbe(ProbeRequest) bool
}

// ProbeSink stores what a probe of the Host, as it was read, found. A result
// for an older generation is dropped.
type ProbeSink interface {
	ProbeFinished(ctx context.Context, host *Host, observation HostObservation) error
}

// HostProbeRepository records that a Host's current result is missing.
type HostProbeRepository interface {
	// MarkHostProbe sets Ready and Reachable to Unknown with the reason,
	// without counting an observation. It returns ErrConflict when the
	// generation changed, and honours the lease fence in the context.
	MarkHostProbe(ctx context.Context, cmd MarkHostProbeCommand) error
}

// ReadyCondition returns the Host's Ready condition, if it has one.
func ReadyCondition(conditions []Condition) (Condition, bool) {
	for _, condition := range conditions {
		if condition.Type == "Ready" {
			return condition, true
		}
	}
	return Condition{}, false
}

// MarkProbe sets Ready and Reachable to Unknown with the reason, and reports
// whether anything changed. The caller counts the revision.
func (h *Host) MarkProbe(reason string, now time.Time) bool {
	changed := false
	for _, conditionType := range []string{"Ready", "Reachable"} {
		next := Condition{Type: conditionType, Status: ConditionUnknown, Reason: reason,
			ObservedGeneration: h.Metadata.Generation, LastTransitionTime: now.UTC()}
		found := false
		for i, current := range h.Status.Conditions {
			if current.Type != conditionType {
				continue
			}
			found = true
			if current.Status != next.Status || current.Reason != reason || current.ObservedGeneration != next.ObservedGeneration {
				h.Status.Conditions = append([]Condition(nil), h.Status.Conditions...)
				h.Status.Conditions[i], changed = next, true
			}
		}
		if !found && len(h.Status.Conditions) < MaxConditions {
			h.Status.Conditions, changed = append(h.Status.Conditions, next), true
		}
	}
	return changed
}

// ProbeAnswer is what a check of a Host says about the server behind it.
type ProbeAnswer int

const (
	// ProbeSaysNothing: the check could not be made, or says neither.
	ProbeSaysNothing ProbeAnswer = iota
	// ProbeAnswered: something answered, even with a refused login or another
	// key.
	ProbeAnswered
	// ProbeUnanswered: no answer came.
	ProbeUnanswered
)

var (
	unansweredReasons = []string{"ConnectionFailed", "ConnectionTimedOut", "ConnectionRefused", "HostNameNotResolved", "AgentDisconnected"}
	answeredReasons   = []string{"AuthenticationFailed", "HostKeyRejected", "HandshakeFailed", "AgentClockWrong"}
)

// AnswerOf reports what the conditions of a check say.
func AnswerOf(conditions []Condition) ProbeAnswer {
	for _, condition := range conditions {
		if condition.Type != "Reachable" {
			continue
		}
		switch {
		case condition.Status == ConditionTrue,
			condition.Status == ConditionFalse && slices.Contains(answeredReasons, condition.Reason):
			return ProbeAnswered
		case condition.Status == ConditionFalse && slices.Contains(unansweredReasons, condition.Reason):
			return ProbeUnanswered
		}
	}
	return ProbeSaysNothing
}

// KeyPresented reports whether a check found the Host's address presenting one
// of the fingerprints instead of the trusted keys. observed are the keys it saw.
func KeyPresented(conditions []Condition, observed []ObservedHostKey, fingerprints []string) bool {
	return ReadyReason(conditions) == "HostKeyChanged" && slices.ContainsFunc(observed, func(key ObservedHostKey) bool {
		return slices.Contains(fingerprints, key.Fingerprint)
	})
}
