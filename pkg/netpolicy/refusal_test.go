package netpolicy

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Each refusal names the one setting that lifts it, and never a value of it.
func TestRefusalSaysWhatToChange(t *testing.T) {
	policy := Policy{
		AllowedPorts: []uint16{22},
		Allow:        []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")},
		Deny:         []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")},
	}
	settings := []string{"ssh.allowedPorts", "ssh.allowPrivate", "ssh.allowLoopback", "ssh.allowedCIDRs", "ssh.deniedCIDRs"}
	for _, tc := range []struct{ endpoint, setting string }{
		{"192.0.2.5:2222", "ssh.allowedPorts"},
		{"203.0.113.5:22", "ssh.allowedCIDRs"},
		{"10.1.2.3:22", "ssh.allowPrivate"},
		{"127.0.0.1:22", "ssh.allowLoopback"},
		{"169.254.10.10:22", "ssh.allowedCIDRs"},
		{"198.51.100.7:22", "ssh.deniedCIDRs"},
		{"[64:ff9b::a00:1]:22", "ssh.allowPrivate"},
		{"169.254.169.254:22", ""},
		{"224.0.0.1:22", ""},
	} {
		err := policy.CheckEndpoint(tc.endpoint)
		var refusal *Refusal
		if !errors.As(err, &refusal) || !errors.Is(err, domain.ErrTargetNotAllowed) {
			t.Fatalf("CheckEndpoint(%s) = %v, want a Refusal", tc.endpoint, err)
		}
		advice := refusal.Advice()
		for _, setting := range settings {
			if got := strings.Contains(advice, setting); got != (setting == tc.setting) {
				t.Errorf("%s: advice %q: names %s = %t", tc.endpoint, advice, setting, got)
			}
		}
		if tc.setting != "" && !strings.Contains(advice, "owner") {
			t.Errorf("%s: advice %q does not say who can change it", tc.endpoint, advice)
		}
		for _, value := range []string{"192.0.2", "198.51.100", "10.1.2.3", "2222"} {
			if strings.Contains(advice, value) {
				t.Errorf("%s: advice %q shows %q", tc.endpoint, advice, value)
			}
		}
	}
}

// Dialing keeps the rule, so a caller can say it too.
func TestDialRefusalKeepsTheRule(t *testing.T) {
	_, err := Policy{}.DialContext(context.Background(), "tcp", "203.0.113.5:22")
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Rule != RulePort {
		t.Fatalf("DialContext = %v, want the port rule", err)
	}
}
