package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ErrHostCheckUnavailable is returned when this process has no host checker.
var ErrHostCheckUnavailable = errors.New("host check is not available")

// ErrHostCheckInProgress is returned when a check of the same Host is running.
var ErrHostCheckInProgress = errors.New("a check of this host is already running")

// hostCheckTimeout bounds one check, whatever the connector's own budget is.
const hostCheckTimeout = 30 * time.Second

// HostChecker verifies one Host the way the controller does. The service
// only reads its answer: the observation is never stored and TrustHostKeys is
// ignored, so a check cannot change what a Host trusts.
type HostChecker interface {
	ReconcileHost(context.Context, *resource.Host) (resource.HostObservation, error)
}

// HostCheck is the answer of an on-demand check. Reason is the Ready reason
// (docs/operator/runbook.md, "Host condition reasons"); Message never holds credentials.
type HostCheck struct {
	HostID    resource.ID `json:"hostId"`
	Ready     bool        `json:"ready"`
	Reachable bool        `json:"reachable"`
	Reason    string      `json:"reason"`
	Message   string      `json:"message,omitempty"`
	CheckedAt time.Time   `json:"checkedAt"`
	// Explanation says what Reason means when the Host is not ready.
	Explanation *resource.Explanation `json:"explanation,omitempty"`
	// Steps says how far the check of an SSH Host came: address, port, hostKey,
	// login and executor, in this order. The check stops at the first one that
	// failed. An agent Host has none, nor one whose access entry cannot be used.
	Steps []resource.CheckStep `json:"steps,omitempty"`
}

// CheckHost verifies a Host now: address policy, host key against the trusted
// keys, and authentication. It sends no command, trusts nothing and writes
// nothing, so the state of the executor is what the last run found. Callers
// need inventory write, because a check opens an outbound SSH connection.
func (s *HostService) CheckHost(ctx context.Context, principal domain.Principal, id resource.ID) (*HostCheck, error) {
	if err := authorizeHostWrite(principal); err != nil {
		return nil, err
	}
	if err := s.scope.requireHostIn(ctx, principal, domain.PermissionInventoryWrite, id); err != nil {
		return nil, err
	}
	if s.checker == nil {
		return nil, ErrHostCheckUnavailable
	}
	host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if _, running := s.checking.LoadOrStore(id, struct{}{}); running {
		return nil, ErrHostCheckInProgress
	}
	defer s.checking.Delete(id)
	ctx, cancel := context.WithTimeout(ctx, hostCheckTimeout)
	defer cancel()
	observed, err := s.checker.ReconcileHost(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("check host: %w", err)
	}
	result := &HostCheck{HostID: id, Reason: "AccessNotVerified", CheckedAt: time.Now().UTC()}
	for _, condition := range observed.Conditions {
		switch condition.Type {
		case "Ready":
			result.Ready = condition.Status == resource.ConditionTrue
			result.Reason, result.Message = condition.Reason, condition.Message
		case "Reachable":
			result.Reachable = condition.Status == resource.ConditionTrue
		}
	}
	if !result.Ready {
		result.Explanation = resource.ExplainHostReason(result.Reason, host.Metadata.Name)
	}
	result.Steps = observed.Steps
	for i := range result.Steps {
		step := &result.Steps[i]
		if step.State != resource.CheckStepFailed {
			continue
		}
		step.Explanation = resource.ExplainCheckStep(step.Name, step.Reason, host.Metadata.Name)
		if !result.Ready {
			result.Explanation = step.Explanation // the step knows more than the reason
		}
	}
	return result, nil
}
