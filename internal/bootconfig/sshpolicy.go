package bootconfig

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// loadSSHTargetPolicy reads the destination policy applied to every SSH dial.
// Destination access is deny-by-default. Operators explicitly enable private
// ranges or configure permitted CIDRs for the deployment.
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
	ports, err := parseAllowedPorts(get("MACHINARCHY_SSH_ALLOWED_PORTS"))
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
