package core

import (
	"encoding/json"
	"errors"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// maxFactsOutput bounds the system.facts output that is decoded.
const maxFactsOutput = 16 << 10

// DecodeHostFacts decodes a system.facts output for the command's Host.
func DecodeHostFacts(c resource.AgentCommand, output []byte) (resource.HostFacts, error) {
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
