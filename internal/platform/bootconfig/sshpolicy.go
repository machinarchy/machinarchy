package bootconfig

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// loadSSHTargetPolicy reads the destination policy applied to every SSH dial.
// Port 22 is allowed unless MACHINARCHY_SSH_ALLOWED_PORTS lists others
// (ADR-117). Private and loopback ranges are denied until an operator enables
// them or lists them in the permitted CIDRs.
func loadSSHTargetPolicy(get func(string, ...string) string) (netpolicy.Policy, error) {
	allowPrivate, err := strconv.ParseBool(get("MACHINARCHY_SSH_ALLOW_PRIVATE", "false"))
	if err != nil {
		return netpolicy.Policy{}, errors.New("MACHINARCHY_SSH_ALLOW_PRIVATE must be true or false")
	}
	allowLoopback, err := strconv.ParseBool(get("MACHINARCHY_SSH_ALLOW_LOOPBACK", "false"))
	if err != nil {
		return netpolicy.Policy{}, errors.New("MACHINARCHY_SSH_ALLOW_LOOPBACK must be true or false")
	}
	allow, err := netpolicy.ParsePrefixes(get("MACHINARCHY_SSH_ALLOWED_CIDRS"))
	if err != nil {
		return netpolicy.Policy{}, fmt.Errorf("MACHINARCHY_SSH_ALLOWED_CIDRS: %w", err)
	}
	deny, err := netpolicy.ParsePrefixes(get("MACHINARCHY_SSH_DENIED_CIDRS"))
	if err != nil {
		return netpolicy.Policy{}, fmt.Errorf("MACHINARCHY_SSH_DENIED_CIDRS: %w", err)
	}
	ports, err := parseAllowedPorts(get("MACHINARCHY_SSH_ALLOWED_PORTS", "22"))
	if err != nil {
		return netpolicy.Policy{}, fmt.Errorf("MACHINARCHY_SSH_ALLOWED_PORTS: %w", err)
	}
	return netpolicy.Policy{AllowPrivate: allowPrivate, AllowLoopback: allowLoopback, Allow: allow, Deny: deny, AllowedPorts: ports}, nil
}

func parseAllowedPorts(value string) ([]uint16, error) {
	var ports []uint16
	seen := make(map[uint16]struct{})
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		port, err := strconv.Atoi(item)
		if err != nil || port < 1 || port > 65535 {
			return nil, errors.New("ports must be integers from 1 through 65535")
		}
		parsed := uint16(port)
		if _, exists := seen[parsed]; exists {
			return nil, errors.New("ports must be unique")
		}
		seen[parsed] = struct{}{}
		ports = append(ports, parsed)
	}
	return ports, nil
}

// HostKeyPolicyWarning returns the reminder logged at start when production
// trusts the first SSH host key it sees (ADR-098), or "" when none is due.
// Production allows tofu only when an operator sets it; it is a warning, not a
// refusal.
func (c Config) HostKeyPolicyWarning() string {
	if c.Environment == Development || c.SSHHostKeyPolicy != "tofu" {
		return ""
	}
	return "MACHINARCHY_SSH_HOST_KEY_POLICY=tofu in production: the first host key a Host presents is trusted and pinned, so someone on the path at first contact can be pinned. " +
		"Prefer approve (an owner checks each key), pinned, or move the Host to an agent."
}

// AuditAnchorWarning returns the reminder logged at start when production
// writes no audit anchors (ADR-063), or "" when none is due. It is a warning,
// not a refusal.
func (c Config) AuditAnchorWarning() string {
	if c.Environment == Development || c.AuditAnchor.Enabled() {
		return ""
	}
	return "MACHINARCHY_AUDIT_ANCHOR_SINK is off in production: someone who can write to the database can rewrite the audit trail or cut its end unseen. " +
		"Set it to file or http, so that the server also keeps the trail's hashes outside the database."
}
