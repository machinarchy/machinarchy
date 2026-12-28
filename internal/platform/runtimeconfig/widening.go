package runtimeconfig

import (
	"net/netip"
	"strconv"
	"strings"
)

// Widens reports whether to may allow something that from does not: execution,
// a program or argument template, or an address that SSH may reach (ADR-123
// §5). It is false only where that is certain, from the lists as written: an
// entry less in an allow list that does not become empty, one more in the deny
// list, a switch turned off. Two entries that mean the same in other words count
// as different.
func Widens(from, to Config) bool {
	return turnedOn(from.Operations.Enabled, to.Operations.Enabled) ||
		allowsMore(words(from.Operations.AllowedPrograms), words(to.Operations.AllowedPrograms)) ||
		turnedOn(from.SSH.AllowPrivate, to.SSH.AllowPrivate) ||
		turnedOn(from.SSH.AllowLoopback, to.SSH.AllowLoopback) ||
		allowsMore(networks(from.SSH.AllowedCIDRs), networks(to.SSH.AllowedCIDRs)) ||
		allowsMore(ports(from.SSH.AllowedPorts), ports(to.SSH.AllowedPorts)) ||
		!within(networks(from.SSH.DeniedCIDRs), networks(to.SSH.DeniedCIDRs))
}

func turnedOn(from, to bool) bool { return !from && to }

// allowsMore compares allow lists. An empty one can mean "no limit", so
// becoming empty is never narrower.
func allowsMore(from, to map[string]bool) bool {
	return !within(to, from) || (len(to) == 0 && len(from) > 0)
}

func within(part, whole map[string]bool) bool {
	for entry := range part {
		if !whole[entry] {
			return false
		}
	}
	return true
}

func words(entries []string) map[string]bool {
	set := make(map[string]bool, len(entries))
	for _, entry := range entries {
		set[strings.Join(strings.Fields(entry), " ")] = true
	}
	return set
}

func networks(entries []string) map[string]bool {
	set := make(map[string]bool, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			entry = prefix.Masked().String()
		}
		set[entry] = true
	}
	return set
}

func ports(entries []int) map[string]bool {
	set := make(map[string]bool, len(entries))
	for _, port := range entries {
		set[strconv.Itoa(port)] = true
	}
	return set
}
