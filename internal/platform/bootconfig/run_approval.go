package bootconfig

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

var errRunApprovalTargets = fmt.Errorf("MACHINARCHY_RUN_APPROVAL_MIN_TARGETS must be 0 (off) to %d", MaxRunApprovalTargets)

// loadRunApproval reads MACHINARCHY_RUN_APPROVAL_MIN_TARGETS, _PROGRAMS and
// _TTL. With neither rule set no run needs approval, as before the setting
// existed.
func loadRunApproval(get func(string, ...string) string) (domain.RunApprovalPolicy, error) {
	policy, err := parseRunApproval(get)
	if err != nil {
		return domain.RunApprovalPolicy{}, err
	}
	if err := validateRunApproval(policy); err != nil {
		return domain.RunApprovalPolicy{}, err
	}
	return policy, nil
}

// parseRunApproval only parses; validateRunApproval applies the bounds.
func parseRunApproval(get func(string, ...string) string) (domain.RunApprovalPolicy, error) {
	policy := domain.RunApprovalPolicy{TTL: DefaultRunApprovalTTL}
	if raw := strings.TrimSpace(get("MACHINARCHY_RUN_APPROVAL_MIN_TARGETS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return domain.RunApprovalPolicy{}, errRunApprovalTargets
		}
		policy.MinTargets = n
	}
	for _, program := range strings.Split(get("MACHINARCHY_RUN_APPROVAL_PROGRAMS"), ",") {
		if program = strings.TrimSpace(program); program != "" {
			policy.Programs = append(policy.Programs, program)
		}
	}
	if raw := strings.TrimSpace(get("MACHINARCHY_RUN_APPROVAL_TTL")); raw != "" {
		ttl, err := parseDurationBounds(raw, "MACHINARCHY_RUN_APPROVAL_TTL", false)
		if err != nil {
			return domain.RunApprovalPolicy{}, err
		}
		policy.TTL = ttl
	}
	return policy, nil
}

// validateRunApproval checks the parsed approval policy.
func validateRunApproval(policy domain.RunApprovalPolicy) error {
	if policy.MinTargets < 0 || policy.MinTargets > MaxRunApprovalTargets {
		return errRunApprovalTargets
	}
	for _, program := range policy.Programs {
		if strings.ContainsAny(program, " \t\r\n\x00") || strings.Contains(program, "*") {
			return fmt.Errorf("MACHINARCHY_RUN_APPROVAL_PROGRAMS must list program names or paths separated by commas, without spaces or wildcards (got %q)", program)
		}
	}
	if policy.TTL < minRunApprovalTTL || policy.TTL > maxRunApprovalTTL {
		return fmt.Errorf("MACHINARCHY_RUN_APPROVAL_TTL must be between %s and %s", minRunApprovalTTL, maxRunApprovalTTL)
	}
	return nil
}
