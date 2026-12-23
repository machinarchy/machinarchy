package netpolicy

import (
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Rule is the part of a Policy that refused a destination.
type Rule int

// The rules a Refusal names.
const (
	// RuleNever covers what no setting allows.
	RuleNever Rule = iota
	RulePort
	RulePrivate
	RuleLoopback
	RuleLinkLocal
	RuleDenied
	RuleOutside
)

// Refusal is a destination the policy does not allow. It matches
// domain.ErrTargetNotAllowed.
type Refusal struct {
	Rule   Rule
	detail string
}

func refuse(rule Rule, format string, args ...any) error {
	return &Refusal{Rule: rule, detail: fmt.Sprintf(format, args...)}
}

func (r *Refusal) Error() string {
	if r.detail == "" {
		return domain.ErrTargetNotAllowed.Error()
	}
	return domain.ErrTargetNotAllowed.Error() + ": " + r.detail
}

// Unwrap lets errors.Is match domain.ErrTargetNotAllowed.
func (r *Refusal) Unwrap() error { return domain.ErrTargetNotAllowed }

// Advice says which rule refused and the one setting to change. It names
// settings, never their values or the destination, so anyone may read it.
func (r *Refusal) Advice() string {
	var refused, change string
	switch r.Rule {
	case RulePort:
		refused, change = "this server does not allow SSH to this port", "add the port to the setting ssh.allowedPorts"
	case RulePrivate:
		refused, change = "this server does not allow private network addresses", "turn on the setting ssh.allowPrivate"
	case RuleLoopback:
		refused, change = "this server does not allow loopback addresses (the server itself)", "turn on the setting ssh.allowLoopback"
	case RuleLinkLocal:
		refused, change = "this server does not allow link-local addresses", "add the address to the setting ssh.allowedCIDRs"
	case RuleDenied:
		refused, change = "this server blocks this address", "remove its range from the setting ssh.deniedCIDRs"
	case RuleOutside:
		refused, change = "this server does not allow addresses outside its list of networks", "add the network to the setting ssh.allowedCIDRs"
	default:
		return "this kind of address or port is never allowed, such as a cloud metadata or multicast address; use another one"
	}
	return refused + "; an owner can " + change + " (machinarchy runtime-config). If you are not an owner, ask one"
}
