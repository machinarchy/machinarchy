package netpolicy

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

// The list of allowed networks limits public addresses, and opens a private,
// loopback or link-local address only through an entry wholly inside such a
// range (ADR-099).
func TestAllowListLimitsWhereHostsMayBeReached(t *testing.T) {
	for _, tc := range []struct {
		name    string
		list    string
		require bool
		addr    string
		want    error // nil: allowed
		rule    Rule
	}{
		{"public outside a private list", "10.0.0.0/8", false, "8.8.8.8", errRefused, RuleOutside},
		{"public outside a public list", "203.0.113.0/24", false, "8.8.8.8", errRefused, RuleOutside},
		{"public inside the list", "203.0.113.0/24", false, "203.0.113.9", nil, 0},
		{"IPv6 outside the list", "2001:db8:1::/48", false, "2001:db8:2::1", errRefused, RuleOutside},
		{"IPv6 inside the list", "2001:db8:1::/48", false, "2001:db8:1::1", nil, 0},
		{"IPv6 is not covered by 0.0.0.0/0", "0.0.0.0/0", false, "2606:4700::1111", errRefused, RuleOutside},
		{"every public address", "0.0.0.0/0,::/0", true, "2606:4700::1111", nil, 0},
		{"mapped IPv4 outside the list", "203.0.113.0/24", false, "::ffff:8.8.8.8", errRefused, RuleOutside},
		{"carried IPv4 outside the list", "64:ff9b::/96", false, "64:ff9b::808:808", errRefused, RuleOutside},
		{"everything does not open private", "0.0.0.0/0", false, "10.1.1.1", errRefused, RulePrivate},
		{"everything does not open loopback", "0.0.0.0/0", false, "127.0.0.1", errRefused, RuleLoopback},
		{"everything does not open link-local", "0.0.0.0/0", false, "169.254.51.9", errRefused, RuleLinkLocal},
		{"all IPv6 does not open unique local", "::/0", false, "fd12::1", errRefused, RulePrivate},
		{"all IPv6 does not open loopback", "::/0", false, "::1", errRefused, RuleLoopback},
		{"half the space does not open private", "0.0.0.0/1", false, "10.1.1.1", errRefused, RulePrivate},
		{"private entry", "10.0.0.0/8", false, "10.1.1.1", nil, 0},
		{"CGNAT entry", "100.64.0.0/16", false, "100.64.0.7", nil, 0},
		{"unique local entry", "fd12::/16", false, "fd12::1", nil, 0},
		{"loopback entry", "127.0.0.1/32", false, "127.0.0.1", nil, 0},
		{"link-local entry", "169.254.50.0/24", false, "169.254.50.9", nil, 0},
		{"metadata wins", "169.254.0.0/16", false, "169.254.169.254", errRefused, RuleNever},
		{"empty list in development", "", false, "8.8.8.8", nil, 0},
		{"empty list in production", "", true, "8.8.8.8", errRefused, RuleOutside},
		{"empty list in production, IPv6", "", true, "2606:4700::1111", errRefused, RuleOutside},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allow, err := ParsePrefixes(tc.list)
			if err != nil {
				t.Fatal(err)
			}
			err = Policy{Allow: allow, RequireList: tc.require}.CheckAddr(netip.MustParseAddr(tc.addr))
			var refusal *Refusal
			switch {
			case tc.want == nil:
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
			case !errors.As(err, &refusal) || refusal.Rule != tc.rule:
				t.Fatalf("got %v, want rule %d", err, tc.rule)
			}
		})
	}
}

var errRefused = errors.New("refused")

func TestAllowPrivateAndLoopbackDoNotNeedTheList(t *testing.T) {
	policy := Policy{AllowPrivate: true, AllowLoopback: true, RequireList: true,
		Allow: []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")}}
	for _, addr := range []string{"10.1.1.1", "127.0.0.1"} {
		if err := policy.CheckAddr(netip.MustParseAddr(addr)); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
}

func TestAllowListAppliesToEveryResolvedAddress(t *testing.T) {
	policy := Policy{Allow: []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")},
		Resolver: fixedResolver{netip.MustParseAddr("203.0.113.5"), netip.MustParseAddr("8.8.8.8")}}
	_, err := policy.Resolve(context.Background(), "host.example")
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Rule != RuleOutside {
		t.Fatalf("got %v, want a refusal for the address outside the list", err)
	}
}

type fixedResolver []netip.Addr

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r, nil
}
