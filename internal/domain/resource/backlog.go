package resource

import (
	"context"
	"time"
)

// Host states of the backlog counts. The words are those of the web UI
// (web/src/status.ts), as fixed metric labels (ADR-044).
const (
	HostCountHealthy     = "healthy"
	HostCountChecking    = "checking"
	HostCountKeyCheck    = "key_check"
	HostCountKeyChanged  = "key_changed"
	HostCountUnreachable = "unreachable"
	HostCountAttention   = "attention"
)

// HostCountStates lists every state, so that a zero is reported too.
func HostCountStates() []string {
	return []string{HostCountHealthy, HostCountChecking, HostCountKeyCheck, HostCountKeyChanged, HostCountUnreachable, HostCountAttention}
}

// HostCountState names a Host by its phase and Ready condition. status is ""
// when the Host has no Ready condition.
func HostCountState(phase HostPhase, status ConditionStatus, reason string) string {
	switch {
	case status == "":
		return HostCountChecking
	case status == ConditionTrue:
		return HostCountHealthy
	case reason == "HostKeyPendingApproval":
		return HostCountKeyCheck
	case reason == "HostKeyChanged":
		return HostCountKeyChanged
	case phase == HostPending || reason == "NotObserved" || reason == ReasonProbePending:
		return HostCountChecking
	}
	switch reason {
	case "ConnectionFailed", "ConnectionRefused", "ConnectionTimedOut", "HostNameNotResolved", "TargetNotAllowed", "AgentDisconnected", "AgentClockWrong":
		return HostCountUnreachable
	}
	return HostCountAttention
}

// Backlog is what waits, over all workspaces. It holds no name of a Host or a
// person. A zero time means that nothing waits.
type Backlog struct {
	PendingApprovals   int
	SuspendedSchedules int
	Hosts              map[string]int
	OldestQueued       time.Time
	OldestUndelivered  time.Time
}

// BacklogReader reads the Backlog in one query.
type BacklogReader interface {
	Backlog(ctx context.Context) (Backlog, error)
}
