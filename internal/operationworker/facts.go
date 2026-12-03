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

// maxFactsOutput bounds the system.facts output that is decoded.
const maxFactsOutput = 16 << 10

// resultFacts returns the facts a successful system.facts result reports for
// the command's Host, or nil. Output that cannot be used is logged (never its
// content) and dropped, so it does not hold back the result's
// acknowledgement; an error means storage failed and the agent should send the
// result again.
func (w *Worker) resultFacts(ctx context.Context, c resource.AgentCommand, result agentv1.Result) (*resource.HostFacts, error) {
	// The result's capability is the agent's claim: it only avoids loading
	// the Operation for every other result.
	if w.facts == nil || result.Status != agentv1.StatusSucceeded || result.Capability != agentv1.CapabilitySystemFacts {
		return nil, nil
	}
	op, err := w.deps.Operations.GetOperation(ctx, c.WorkspaceID, c.OperationID)
	if errors.Is(err, resource.ErrOperationNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the Operation of a facts result: %w", err)
	}
	if op.Spec.Capability == nil || op.Spec.Capability.Name != agentv1.CapabilitySystemFacts {
		return nil, nil
	}
	facts, err := decodeHostFacts(c, result.Output)
	if err == nil {
		err = facts.Validate(time.Now())
	}
	if err != nil {
		w.deps.Logger.Warn("host facts rejected", "operation_id", c.OperationID, "host_id", c.HostID, "error", err)
		return nil, nil
	}
	return &facts, nil
}

func decodeHostFacts(c resource.AgentCommand, output []byte) (resource.HostFacts, error) {
	if len(output) > maxFactsOutput {
		return resource.HostFacts{}, errors.New("facts output is too large")
	}
	var reported agentv1.SystemFacts
	if err := json.Unmarshal(output, &reported); err != nil {
		// The decoder's message can quote the output.
		return resource.HostFacts{}, errors.New("facts output is not valid")
	}
	return resource.HostFacts{
		WorkspaceID: c.WorkspaceID, HostID: c.HostID, CollectedAt: reported.CollectedAt.UTC(),
		OSPlatform: reported.OS.Platform, OSName: reported.OS.Name, OSVersion: reported.OS.Version, Kernel: reported.OS.Kernel,
		Architecture: reported.Architecture, LogicalCPUs: reported.LogicalCPUs,
		Memory: capacity(reported.Memory), RootFS: capacity(reported.RootFS),
		Disks: disks(reported.Disks), Interfaces: interfaces(reported.Interfaces),
		Custom: reported.Custom, CustomTruncated: reported.CustomTruncated,
	}, nil
}

func disks(reported []agentv1.DiskFacts) []resource.Disk {
	var out []resource.Disk
	for _, d := range reported {
		out = append(out, resource.Disk(d))
	}
	return out
}

func interfaces(reported []agentv1.InterfaceFacts) []resource.NetworkInterface {
	var out []resource.NetworkInterface
	for _, i := range reported {
		out = append(out, resource.NetworkInterface(i))
	}
	return out
}

func capacity(reported *agentv1.CapacityFacts) *resource.Capacity {
	if reported == nil {
		return nil
	}
	return &resource.Capacity{TotalBytes: reported.TotalBytes, AvailableBytes: reported.AvailableBytes}
}
