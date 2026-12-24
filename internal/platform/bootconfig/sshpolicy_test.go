package bootconfig

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadSSHTargetPolicy(t *testing.T) {
	t.Run("defaults allow port 22 and deny private and loopback networks", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_SSH_ALLOWED_CIDRS", "")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		policy := cfg.SSHTargetPolicy
		if policy.AllowPrivate || policy.AllowLoopback || len(policy.Allow) != 0 || len(policy.Deny) != 0 || !slices.Equal(policy.AllowedPorts, []uint16{22}) {
			t.Fatalf("unexpected default policy: %+v", policy)
		}
	})

	t.Run("a port list replaces the default", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_SSH_ALLOWED_PORTS", "2222")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if got := cfg.SSHTargetPolicy.AllowedPorts; !slices.Equal(got, []uint16{2222}) {
			t.Fatalf("ports = %v, want 2222 only", got)
		}
	})

	t.Run("explicit configuration", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_SSH_ALLOW_PRIVATE", "false")
		t.Setenv("MACHINARCHY_SSH_ALLOW_LOOPBACK", "true")
		t.Setenv("MACHINARCHY_SSH_ALLOWED_CIDRS", "10.20.0.0/16, 192.0.2.7")
		t.Setenv("MACHINARCHY_SSH_DENIED_CIDRS", "10.20.99.0/24")
		t.Setenv("MACHINARCHY_SSH_ALLOWED_PORTS", "22,2222")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		policy := cfg.SSHTargetPolicy
		if policy.AllowPrivate || !policy.AllowLoopback || len(policy.Allow) != 2 || len(policy.Deny) != 1 || len(policy.AllowedPorts) != 2 || policy.AllowedPorts[0] != 22 || policy.AllowedPorts[1] != 2222 {
			t.Fatalf("unexpected policy: %+v", policy)
		}
	})

	t.Run("rejects invalid values", func(t *testing.T) {
		for key, value := range map[string]string{
			"MACHINARCHY_SSH_ALLOW_PRIVATE":  "maybe",
			"MACHINARCHY_SSH_ALLOW_LOOPBACK": "sometimes",
			"MACHINARCHY_SSH_ALLOWED_CIDRS":  "10.0.0.0/8,banana",
			"MACHINARCHY_SSH_DENIED_CIDRS":   "300.1.1.1/8",
			"MACHINARCHY_SSH_ALLOWED_PORTS":  "22,65536",
		} {
			t.Run(key, func(t *testing.T) {
				setCommonEnv(t)
				t.Setenv(key, value)
				if _, err := Load(); err == nil {
					t.Errorf("Load() accepted %s=%q", key, value)
				}
			})
		}
	})
}

func TestHostKeyPolicyWarning(t *testing.T) {
	cases := []struct {
		env    Environment
		policy string
		warn   bool
	}{
		{Production, "tofu", true},
		{Production, "approve", false},
		{Production, "pinned", false},
		{Development, "tofu", false},
		{Development, "approve", false},
	}
	for _, tc := range cases {
		got := Config{Environment: tc.env, SSHHostKeyPolicy: tc.policy}.HostKeyPolicyWarning()
		if (got != "") != tc.warn {
			t.Errorf("%s/%s: warning = %q, want warning %v", tc.env, tc.policy, got, tc.warn)
		}
	}
}

func TestAuditAnchorWarning(t *testing.T) {
	cases := []struct {
		env  Environment
		sink string
		warn bool
	}{
		{Production, "", true},
		{Production, AuditAnchorOff, true},
		{Production, AuditAnchorFile, false},
		{Production, AuditAnchorHTTP, false},
		{Development, "", false},
		{Development, AuditAnchorOff, false},
		{Development, AuditAnchorFile, false},
	}
	for _, tc := range cases {
		got := Config{Environment: tc.env, AuditAnchor: AuditAnchorConfig{Sink: tc.sink}}.AuditAnchorWarning()
		if (got != "") != tc.warn {
			t.Errorf("%s/%q: warning = %q, want warning %v", tc.env, tc.sink, got, tc.warn)
		}
		if tc.warn && !strings.Contains(got, "MACHINARCHY_AUDIT_ANCHOR_SINK") {
			t.Errorf("%s/%q: warning %q does not name the setting", tc.env, tc.sink, got)
		}
	}
}

func TestProductionRequiresAllowedCIDRs(t *testing.T) {
	cases := map[string]struct {
		env, cidrs string
		wantErr    bool
	}{
		"production without CIDRs is refused":    {"production", "", true},
		"production with blank CIDRs is refused": {"production", " , ", true},
		"production with a CIDR":                 {"production", "10.0.0.0/8", false},
		"production with every public address":   {"production", "0.0.0.0/0", false},
		"development without CIDRs":              {"development", "", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			setCommonEnv(t)
			t.Setenv("MACHINARCHY_ENVIRONMENT", tc.env)
			t.Setenv("MACHINARCHY_SSH_ALLOWED_CIDRS", tc.cidrs)
			_, err := Load()
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "MACHINARCHY_SSH_ALLOWED_CIDRS") {
					t.Fatalf("Load() error = %v, want one naming MACHINARCHY_SSH_ALLOWED_CIDRS", err)
				}
				return
			}
			if err != nil && strings.Contains(err.Error(), "MACHINARCHY_SSH_ALLOWED_CIDRS") {
				t.Fatalf("Load() error = %v, want no CIDR error", err)
			}
		})
	}
}
