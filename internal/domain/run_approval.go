package domain

import (
	"slices"
	"time"
)

// RunApprovalPolicy says which runs wait for a second person's approval
// (ADR-066). The zero value requires none: both rules are off.
type RunApprovalPolicy struct {
	// MinTargets: a run on more hosts than this needs approval; 0 turns the rule off.
	MinTargets int
	// Programs: a run that starts one of these programs (by path or base name,
	// also behind sudo, env and the like), or a task with exactly one of these
	// names, needs approval.
	Programs []string
	// TTL is how long a pending run waits before it is cancelled.
	TTL time.Duration
	// Requests lets people who may not run a command ask an owner for it
	// (ADR-139). It is no rule: it holds nothing that could run before.
	Requests bool
}

// Enabled reports whether any rule is on.
func (p RunApprovalPolicy) Enabled() bool { return p.MinTargets > 0 || len(p.Programs) > 0 }

// Required reports whether a task on targets hosts needs approval (ADR-066,
// ADR-081 §2). names are what the program list is matched against: the task
// name and, for a command, its program and base name.
func (p RunApprovalPolicy) Required(names []string, targets int, readOnly bool) bool {
	return p.Listed(names) != "" || p.TooMany(targets, readOnly)
}

// Listed returns the first of names that is on the program list, "" for none.
func (p RunApprovalPolicy) Listed(names []string) string {
	for _, name := range names {
		if slices.Contains(p.Programs, name) {
			return name
		}
	}
	return ""
}

// TooMany is the target-count rule. It skips read-only tasks.
func (p RunApprovalPolicy) TooMany(targets int, readOnly bool) bool {
	return p.MinTargets > 0 && targets > p.MinTargets && !readOnly
}
