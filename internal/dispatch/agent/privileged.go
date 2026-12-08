package agent

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// errorClassAgentTooOld: the agent would discard a privileged command without
// a result, so none is sent.
const errorClassAgentTooOld = "agent_version_unsupported"

// forwardsPrivileged reports whether an agent of this version forwards the
// privileged task: configuration tasks need agent 0.6.0 (0.7.0 with secret
// references), the others 0.4.0. A
// version that is not a release number is a development build and is trusted:
// an old one never runs the task either.
func forwardsPrivileged(task resource.TaskSpec, version string) bool {
	minimum := 4
	if task.Name == agentv1.TaskConfigObserve || task.Name == agentv1.TaskConfigApply {
		minimum = 6
		// Secret values need 0.7.0.
		if refs, _, err := taskRefs(task); err != nil || len(refs) > 0 {
			minimum = 7
		}
	}
	parts := strings.SplitN(strings.TrimPrefix(version, "v"), ".", 3)
	if len(parts) != 3 {
		return true
	}
	major, majorErr := strconv.Atoi(parts[0])
	minor, minorErr := strconv.Atoi(parts[1])
	return majorErr != nil || minorErr != nil || major > 0 || minor >= minimum
}

// recordResultRootExecutor keeps what a privileged result told about the
// Host's root executor service.
func (a *Adapter) recordResultRootExecutor(ctx context.Context, c resource.AgentCommand, result agentv1.Result) {
	// The result's capability is the agent's claim: it only avoids loading the
	// Operation for every other result.
	switch result.Capability {
	case agentv1.TaskExecutorProbe, agentv1.TaskConfigObserve, agentv1.TaskConfigApply:
	default:
		return
	}
	if result.Status != agentv1.StatusSucceeded && result.Status != agentv1.StatusRejected {
		return
	}
	code, version := result.Code, ""
	if result.Status == agentv1.StatusSucceeded {
		code, version = "", resource.RootExecutorVersion(result.Output)
	} else if code == "" {
		return
	}
	err := func() error {
		op, err := a.sink.Operations.GetOperation(ctx, c.WorkspaceID, c.OperationID)
		if errors.Is(err, resource.ErrOperationNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the Operation of a privileged result: %w", err)
		}
		if !op.Spec.Task.Privileged() {
			return nil
		}
		for _, target := range op.Spec.Targets {
			if target.HostID == c.HostID {
				changed, err := a.sink.RecordRootExecutor(ctx, c.WorkspaceID, target, code, version)
				if err != nil || !changed || a.deps.HostRechecker == nil {
					return err
				}
				return a.deps.HostRechecker.RequestHostRecheck(ctx, c.WorkspaceID, c.HostID, "root-executor-changed")
			}
		}
		return nil
	}()
	if err != nil {
		a.sink.Logger.Warn("record Host root executor failed", "host_id", c.HostID, "error", err)
	}
}
