package bootstrap

// The policies read from the current runtime configuration, so a published
// change applies without a restart.

import (
	"log/slog"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

func (r *Runtime) targetPolicyProvider(fallback netpolicy.Policy) func() netpolicy.Policy {
	return func() netpolicy.Policy {
		snapshot, ok := r.snapshots.Current()
		if !ok {
			return fallback
		}
		cfg := snapshot.Revision.Config.SSH
		allowed, err := netpolicy.ParsePrefixes(strings.Join(cfg.AllowedCIDRs, ","))
		if err != nil {
			slog.Warn("parse allowed CIDRs", "error", err)
		}
		denied, err := netpolicy.ParsePrefixes(strings.Join(cfg.DeniedCIDRs, ","))
		if err != nil {
			slog.Warn("parse denied CIDRs", "error", err)
		}
		ports := make([]uint16, 0, len(cfg.AllowedPorts))
		for _, port := range cfg.AllowedPorts {
			if port < 1 || port > int(^uint16(0)) {
				slog.Warn("invalid allowed port: must be between 1 and 65535",
					"port", port,
				)
				continue
			}

			ports = append(ports, uint16(port))
		}
		return netpolicy.Policy{AllowPrivate: cfg.AllowPrivate, AllowLoopback: cfg.AllowLoopback, Allow: allowed, RequireList: r.requireAllowedCIDRs, Deny: denied, AllowedPorts: ports, DialTimeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second}
	}
}

func (r *Runtime) executionPolicyProvider(fallback domain.ExecutionPolicy) func() domain.ExecutionPolicy {
	return func() domain.ExecutionPolicy {
		snapshot, ok := r.snapshots.Current()
		if !ok {
			return fallback
		}
		policy, err := domain.NewExecutionPolicy(snapshot.Revision.Config.Operations.Enabled, snapshot.Revision.Config.Operations.AllowedPrograms)
		if err != nil {
			return domain.ExecutionPolicy{}
		}
		return policy
	}
}
