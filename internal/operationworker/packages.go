package operationworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// resultPackages returns the inventory a successful system.packages result
// reports for the command's Host, or nil. As with facts, unusable output is
// logged without its content and dropped, leaving the stored inventory; an
// error means storage failed.
func (w *Worker) resultPackages(ctx context.Context, c resource.AgentCommand, result agentv1.Result) (*resource.HostPackages, error) {
	if result.Status != agentv1.StatusSucceeded || result.Capability != agentv1.CapabilitySystemPackages {
		return nil, nil
	}
	op, err := w.deps.Operations.GetOperation(ctx, c.WorkspaceID, c.OperationID)
	if errors.Is(err, resource.ErrOperationNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the Operation of a packages result: %w", err)
	}
	if op.Spec.Capability == nil || op.Spec.Capability.Name != agentv1.CapabilitySystemPackages {
		return nil, nil
	}
	packages, err := decodeHostPackages(c, result.Output)
	if err == nil {
		err = packages.Validate(time.Now())
	}
	if err != nil {
		w.deps.Logger.Warn("host package inventory rejected", "operation_id", c.OperationID, "host_id", c.HostID, "error", err)
		return nil, nil
	}
	return &packages, nil
}

func decodeHostPackages(c resource.AgentCommand, output []byte) (resource.HostPackages, error) {
	if len(output) > agentv1.MaxPackagesOutput {
		return resource.HostPackages{}, errors.New("packages output is too large")
	}
	var reported agentv1.SystemPackages
	if err := json.Unmarshal(output, &reported); err != nil {
		// The decoder's message can quote the output.
		return resource.HostPackages{}, errors.New("packages output is not valid")
	}
	// Refused before copying, whatever the agent enforced.
	if len(reported.Packages) > agentv1.MaxPackages {
		return resource.HostPackages{}, errors.New("packages output lists too many packages")
	}
	packages := resource.HostPackages{WorkspaceID: c.WorkspaceID, HostID: c.HostID, CollectedAt: reported.CollectedAt.UTC(),
		Manager: reported.Manager, Truncated: reported.Truncated}
	for _, p := range reported.Packages {
		packages.Packages = append(packages.Packages, resource.HostPackage(p))
	}
	packages.Normalize()
	return packages, nil
}
