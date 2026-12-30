package bootconfig

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// loadSSH reads where Hosts may be reached, how their keys are trusted, and
// what checks and prepares them.
func (c *Config) loadSSH(get getter) error {
	var wrong Mistakes
	wrong.add(c.loadSSHTargetPolicy(get))
	// Development pins the keys seen on first contact; production waits for
	// an owner to approve them. ca needs per-profile keys, so it is not a
	// deployment default.
	hostKeyDefault := "approve"
	if c.Environment == Development {
		hostKeyDefault = "tofu"
	}
	c.SSHHostKeyPolicy = strings.ToLower(get("MACHINARCHY_SSH_HOST_KEY_POLICY", hostKeyDefault))
	switch c.SSHHostKeyPolicy {
	case "tofu", "approve", "pinned":
	default:
		wrong.add(errors.New("MACHINARCHY_SSH_HOST_KEY_POLICY must be tofu, approve or pinned"))
	}
	var err error
	c.HostProbeSlots, err = numberSetting(get, "MACHINARCHY_HOST_PROBE_SLOTS", domain.DefaultProbeSlots, 1, domain.MaxDispatchSlots)
	wrong.add(err)
	c.ExecutorDir = strings.TrimSpace(get("MACHINARCHY_EXECUTOR_DIR", ""))
	if c.ExecutorDir != "" && !filepath.IsAbs(c.ExecutorDir) {
		wrong.add(errors.New("MACHINARCHY_EXECUTOR_DIR must be an absolute path"))
	}
	return wrong.err()
}

// loadSSHTargetPolicy reads the destination policy applied to every SSH dial.
// Port 22 is allowed unless MACHINARCHY_SSH_ALLOWED_PORTS lists others
// (ADR-117). Private and loopback ranges are denied until an operator enables
// them or lists them in the permitted CIDRs.
func (c *Config) loadSSHTargetPolicy(get getter) error {
	var policy netpolicy.Policy
	var wrong Mistakes
	var err error
	policy.AllowPrivate, err = boolSetting(get, "MACHINARCHY_SSH_ALLOW_PRIVATE", false)
	wrong.add(err)
	policy.AllowLoopback, err = boolSetting(get, "MACHINARCHY_SSH_ALLOW_LOOPBACK", false)
	wrong.add(err)
	if policy.Allow, err = netpolicy.ParsePrefixes(get("MACHINARCHY_SSH_ALLOWED_CIDRS")); err != nil {
		wrong.add(fmt.Errorf("MACHINARCHY_SSH_ALLOWED_CIDRS: %w", err))
	} else if c.Environment == Production && len(policy.Allow) == 0 {
		// ADR-099: production states where Hosts may be reached. 0.0.0.0/0,::/0
		// means every public address is intended.
		wrong.add(errors.New("MACHINARCHY_SSH_ALLOWED_CIDRS is required in production: list the networks Hosts may be reached on (0.0.0.0/0 and ::/0 for every public address)"))
	}
	if policy.Deny, err = netpolicy.ParsePrefixes(get("MACHINARCHY_SSH_DENIED_CIDRS")); err != nil {
		wrong.add(fmt.Errorf("MACHINARCHY_SSH_DENIED_CIDRS: %w", err))
	}
	if policy.AllowedPorts, err = parseAllowedPorts(get("MACHINARCHY_SSH_ALLOWED_PORTS", "22")); err != nil {
		wrong.add(fmt.Errorf("MACHINARCHY_SSH_ALLOWED_PORTS: %w", err))
	}
	c.SSHTargetPolicy = policy
	return wrong.err()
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
