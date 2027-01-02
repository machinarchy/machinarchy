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

// loadRunApproval reads MACHINARCHY_RUN_APPROVAL_MIN_TARGETS, _PROGRAMS and
// _TTL, and MACHINARCHY_RUN_REQUESTS_ENABLED. With neither rule set no run needs
// approval, as before the setting existed; requests are off unless turned on.
func loadRunApproval(get getter) (domain.RunApprovalPolicy, error) {
	policy := domain.RunApprovalPolicy{TTL: DefaultRunApprovalTTL}
	var wrong Mistakes
	if raw := strings.TrimSpace(get("MACHINARCHY_RUN_APPROVAL_MIN_TARGETS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > MaxRunApprovalTargets {
			wrong.add(fmt.Errorf("MACHINARCHY_RUN_APPROVAL_MIN_TARGETS must be a whole number from 0 (off) to %d", MaxRunApprovalTargets))
		}
		policy.MinTargets = n
	}
	for _, program := range strings.Split(get("MACHINARCHY_RUN_APPROVAL_PROGRAMS"), ",") {
		if program = strings.TrimSpace(program); program == "" {
			continue
		}
		if strings.ContainsAny(program, " \t\r\n\x00") || strings.Contains(program, "*") {
			wrong.add(fmt.Errorf("MACHINARCHY_RUN_APPROVAL_PROGRAMS must list program names or paths separated by commas, without spaces or wildcards (got %q)", program))
		}
		policy.Programs = append(policy.Programs, program)
	}
	if raw := strings.TrimSpace(get("MACHINARCHY_RUN_APPROVAL_TTL")); raw != "" {
		ttl, err := time.ParseDuration(raw)
		if err != nil || ttl < minRunApprovalTTL || ttl > maxRunApprovalTTL {
			wrong.add(fmt.Errorf("MACHINARCHY_RUN_APPROVAL_TTL must be a duration from %s to %s, %s", shortDuration(minRunApprovalTTL), shortDuration(maxRunApprovalTTL), writtenLike))
		}
		policy.TTL = ttl
	}
	var err error
	if policy.Requests, err = boolSetting(get, "MACHINARCHY_RUN_REQUESTS_ENABLED", false); err != nil {
		wrong.add(err)
	}
	if len(wrong) > 0 {
		return domain.RunApprovalPolicy{}, wrong
	}
	return policy, nil
}
