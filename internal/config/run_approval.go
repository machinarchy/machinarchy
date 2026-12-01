package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Run approval bounds (ADR-066).
const (
	MaxRunApprovalTargets = 200
	DefaultRunApprovalTTL = time.Hour
	minRunApprovalTTL     = time.Minute
	maxRunApprovalTTL     = 7 * 24 * time.Hour
)

// loadRunApproval reads MACHINARCHY_RUN_APPROVAL_MIN_TARGETS, _PROGRAMS and
// _TTL. With neither rule set no run needs approval, as before the setting existed.
func loadRunApproval(get func(string, ...string) string) (domain.RunApprovalPolicy, error) {
	policy := domain.RunApprovalPolicy{TTL: DefaultRunApprovalTTL}
	if raw := strings.TrimSpace(get("MACHINARCHY_RUN_APPROVAL_MIN_TARGETS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > MaxRunApprovalTargets {
			return domain.RunApprovalPolicy{}, fmt.Errorf("MACHINARCHY_RUN_APPROVAL_MIN_TARGETS must be 0 (off) to %d", MaxRunApprovalTargets)
		}
		policy.MinTargets = n
	}
	for _, program := range strings.Split(get("MACHINARCHY_RUN_APPROVAL_PROGRAMS"), ",") {
		program = strings.TrimSpace(program)
		if program == "" {
			continue
		}
		if strings.ContainsAny(program, " \t\r\n\x00") || strings.Contains(program, "*") {
			return domain.RunApprovalPolicy{}, fmt.Errorf("MACHINARCHY_RUN_APPROVAL_PROGRAMS must list program names or paths separated by commas, without spaces or wildcards (got %q)", program)
		}
		policy.Programs = append(policy.Programs, program)
	}
	if raw := strings.TrimSpace(get("MACHINARCHY_RUN_APPROVAL_TTL")); raw != "" {
		ttl, err := parseDurationBounds(raw, "MACHINARCHY_RUN_APPROVAL_TTL", false)
		if err != nil {
			return domain.RunApprovalPolicy{}, err
		}
		if ttl < minRunApprovalTTL || ttl > maxRunApprovalTTL {
			return domain.RunApprovalPolicy{}, fmt.Errorf("MACHINARCHY_RUN_APPROVAL_TTL must be between %s and %s", minRunApprovalTTL, maxRunApprovalTTL)
		}
		policy.TTL = ttl
	}
	return policy, nil
}
