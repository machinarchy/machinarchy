package domain

import (
	"path"
	"slices"
	"time"

	agentv1 "github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

// RunApprovalPolicy says which runs wait for a second person's approval
// (ADR-066). The zero value requires none: both rules are off.
type RunApprovalPolicy struct {
	// MinTargets: a run on more hosts than this needs approval; 0 turns the rule off.
	MinTargets int
	// Programs: a run of one of these programs (argv[0], or its base name), or of
	// a capability with exactly one of these names, needs approval.
	Programs []string
	// TTL is how long a pending run waits before it is cancelled.
	TTL time.Duration
}

// Enabled reports whether any rule is on.
func (p RunApprovalPolicy) Enabled() bool { return p.MinTargets > 0 || len(p.Programs) > 0 }

// Required reports whether a run of argv on targets hosts needs approval.
func (p RunApprovalPolicy) Required(argv []string, targets int) bool {
	if p.MinTargets > 0 && targets > p.MinTargets {
		return true
	}
	if len(argv) == 0 {
		return false
	}
	for _, program := range p.Programs {
		if argv[0] == program || path.Base(argv[0]) == program {
			return true
		}
	}
	return false
}

// RequiredForCapability reports whether a capability run on targets hosts
// needs approval (ADR-069). The target-count rule skips read-only
// capabilities; every other name, known or not, is covered by it. Listing the
// exact name holds a capability whether or not it is read-only.
func (p RunApprovalPolicy) RequiredForCapability(name string, targets int) bool {
	if slices.Contains(p.Programs, name) {
		return true
	}
	return p.MinTargets > 0 && targets > p.MinTargets && !readOnlyCapability(name)
}

func readOnlyCapability(name string) bool {
	switch name {
	case agentv1.CapabilityRuntimeInfo, agentv1.CapabilitySystemFacts, agentv1.CapabilityServiceStatus,
		agentv1.CapabilitySystemPackages:
		return true
	}
	return false
}
