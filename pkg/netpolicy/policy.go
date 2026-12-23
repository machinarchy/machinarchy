// Package netpolicy decides which network destinations Machinarchy may dial and
// dials them safely. Hostnames are resolved once under the policy and the
// validated address is the address actually dialed, so a DNS answer that changes
// between the check and the connection (DNS rebinding) cannot bypass it.
//
// Rules, in order:
//
//  1. Unspecified, multicast, broadcast, "this network" (0.0.0.0/8), zoned
//     addresses, and well-known cloud metadata addresses are always denied.
//     An IPv6 address that carries an IPv4 address (NAT64 64:ff9b::/96, 6to4
//     2002::/16, Teredo 2001::/32) is denied when that IPv4 address is.
//  2. Addresses inside Deny are denied.
//  3. An address inside Allow is allowed. A loopback, link-local or private
//     address is opened only by an entry that lies wholly inside such a range:
//     10.0.0.0/8 does, 0.0.0.0/0 does not.
//  4. Loopback is denied unless AllowLoopback is set.
//  5. Link-local unicast (169.254.0.0/16, fe80::/10) is denied.
//  6. Private ranges (RFC 1918, CGNAT 100.64.0.0/10, fc00::/7) are allowed only
//     when AllowPrivate is set.
//  7. Everything else (public addresses) is allowed when Allow is empty and
//     RequireList is not set; otherwise it must be inside Allow (rule 3).
//  8. TCP ports are denied unless explicitly present in AllowedPorts.
//
// A hostname is allowed only if every address it resolves to is allowed.
//
// The policy limits where connections may go; it does not replace network-layer
// egress controls, which should be applied as defense in depth.
package netpolicy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Resolver looks up the addresses of a hostname. *net.Resolver satisfies it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Policy is an immutable-by-convention destination policy. The zero value is the
// strictest about special ranges: no private, no loopback. Without an allow
// list it lets public addresses through unless RequireList is set.
type Policy struct {
	AllowPrivate  bool
	AllowLoopback bool
	Allow         []netip.Prefix
	Deny          []netip.Prefix
	AllowedPorts  []uint16
	// RequireList refuses public addresses while Allow is empty (production,
	// ADR-099).
	RequireList bool
	// Resolver defaults to net.DefaultResolver.
	Resolver Resolver
	// DialTimeout bounds one connection attempt; it defaults to 10 seconds.
	DialTimeout time.Duration
}

// Default allows public destinations by address only. Every TCP port remains
// denied until explicitly listed; private and special ranges remain restricted.
func Default() Policy { return Policy{} }

var (
	cgnat = netip.MustParsePrefix("100.64.0.0/10")

	// IPv6 ranges that carry an IPv4 address (AUDIT S-19).
	nat64Prefix     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourPrefix = netip.MustParsePrefix("2002::/16")
	teredoPrefix    = netip.MustParsePrefix("2001::/32")

	// Addresses of cloud instance-metadata services. Reaching them through a
	// managed-host record would expose instance credentials, so they stay denied
	// even when an Allow range covers them.
	metadataAddrs = []netip.Addr{
		netip.MustParseAddr("169.254.169.254"),
		netip.MustParseAddr("169.254.170.2"),
		netip.MustParseAddr("100.100.100.200"),
		netip.MustParseAddr("fd00:ec2::254"),
	}
)

// embeddedIPv4 returns the IPv4 addresses an IPv6 address reaches through a
// translation or tunnelling mechanism: NAT64 (64:ff9b::/96, RFC 6052), 6to4
// (2002::/16, RFC 3056) and Teredo (2001::/32, RFC 4380: the server and the
// inverted client address).
func embeddedIPv4(addr netip.Addr) []netip.Addr {
	if !addr.Is6() || addr.Is4In6() {
		return nil
	}
	b := addr.As16()
	switch {
	case nat64Prefix.Contains(addr):
		return []netip.Addr{netip.AddrFrom4([4]byte(b[12:16]))}
	case sixToFourPrefix.Contains(addr):
		return []netip.Addr{netip.AddrFrom4([4]byte(b[2:6]))}
	case teredoPrefix.Contains(addr):
		client := [4]byte{b[12] ^ 0xff, b[13] ^ 0xff, b[14] ^ 0xff, b[15] ^ 0xff}
		return []netip.Addr{netip.AddrFrom4([4]byte(b[4:8])), netip.AddrFrom4(client)}
	}
	return nil
}

// CheckAddr reports whether dialing addr is permitted.
func (p Policy) CheckAddr(addr netip.Addr) error {
	addr = addr.Unmap()
	deny := func(rule Rule, reason string) error {
		return refuse(rule, "%s is %s", addr, reason)
	}
	switch {
	case !addr.IsValid():
		return refuse(RuleNever, "invalid address")
	case addr.Zone() != "":
		return deny(RuleNever, "a zoned address")
	case addr.IsUnspecified():
		return deny(RuleNever, "unspecified")
	case addr.IsMulticast():
		return deny(RuleNever, "multicast")
	case addr.Is4() && (addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) || addr.As4()[0] == 0):
		return deny(RuleNever, "a broadcast or this-network address")
	}
	for _, metadata := range metadataAddrs {
		if addr == metadata {
			return deny(RuleNever, "a cloud metadata address")
		}
	}
	// A NAT64, 6to4 or Teredo address reaches the IPv4 host it carries, so
	// that address must pass the policy too (AUDIT S-19).
	for _, v4 := range embeddedIPv4(addr) {
		if err := p.CheckAddr(v4); err != nil {
			rule := RuleNever
			var inner *Refusal
			if errors.As(err, &inner) {
				rule = inner.Rule
			}
			return refuse(rule, "%s carries IPv4 %s, which is not allowed", addr, v4)
		}
	}
	for _, prefix := range p.Deny {
		if prefix.Contains(addr) {
			return deny(RuleDenied, "in a denied range")
		}
	}
	local := isLocal(addr)
	for _, prefix := range p.Allow {
		if prefix.Contains(addr) && (!local || withinLocal(prefix)) {
			return nil
		}
	}
	switch {
	case addr.IsLoopback():
		if !p.AllowLoopback {
			return deny(RuleLoopback, "a loopback address")
		}
	case addr.IsLinkLocalUnicast():
		return deny(RuleLinkLocal, "a link-local address")
	case addr.IsPrivate() || cgnat.Contains(addr):
		if !p.AllowPrivate {
			return deny(RulePrivate, "a private address")
		}
	case p.RequireList || len(p.Allow) > 0:
		return deny(RuleOutside, "outside the allowed networks")
	}
	return nil
}

// localPrefixes are the loopback, link-local and private ranges.
var localPrefixes = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("fc00::/7"), cgnat,
}

func isLocal(addr netip.Addr) bool {
	for _, local := range localPrefixes {
		if local.Contains(addr) {
			return true
		}
	}
	return false
}

// withinLocal reports whether every address of prefix is in one local range.
func withinLocal(prefix netip.Prefix) bool {
	for _, local := range localPrefixes {
		if local.Bits() <= prefix.Bits() && local.Contains(prefix.Addr()) {
			return true
		}
	}
	return false
}

// CheckHost checks host only when it is an IP literal, without any DNS lookup.
// Hostnames pass here and are enforced when they are resolved for dialing.
func (p Policy) CheckHost(host string) error {
	if addr, ok := parseLiteral(host); ok {
		return p.CheckAddr(addr)
	}
	return nil
}

// CheckEndpoint checks a "host:port" endpoint as far as it can without any DNS
// lookup: an IP literal against the address rules and a numeric port against
// AllowedPorts. An empty endpoint, a hostname and a port that cannot be parsed
// pass here; dialing enforces the full policy.
func (p Policy) CheckEndpoint(endpoint string) error {
	endpoint = strings.TrimSpace(endpoint)
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return p.CheckHost(endpoint)
	}
	if err := p.CheckHost(host); err != nil {
		return err
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil //nolint:nilerr // dialing enforces the port policy
	}
	return p.CheckPort(uint16(number))
}

// Resolve returns the addresses host may be dialed at. An IP literal is checked
// directly; a hostname is resolved once and every answer must be permitted.
func (p Policy) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, ok := parseLiteral(host); ok {
		if err := p.CheckAddr(addr); err != nil {
			return nil, err
		}
		return []netip.Addr{addr.Unmap()}, nil
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, fmt.Errorf("%w: host is required", domain.ErrInvalidInput)
	}
	resolver := p.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addrs, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve target host: %w", err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("resolve target host: no addresses found")
	}
	for _, addr := range addrs {
		if err := p.CheckAddr(addr); err != nil {
			return nil, err
		}
	}
	return addrs, nil
}

// DialContext resolves address under the policy and dials the validated IP
// directly, never the hostname. It has the signature of net.Dialer.DialContext
// and only supports the "tcp" network.
func (p Policy) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" {
		return nil, fmt.Errorf("%w: unsupported network %q", domain.ErrInvalidInput, network)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid target address: %w", domain.ErrInvalidInput, err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return nil, fmt.Errorf("%w: invalid target port", domain.ErrInvalidInput)
	}
	if err := p.CheckPort(uint16(portNumber)); err != nil {
		return nil, err
	}
	addrs, err := p.Resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	timeout := p.DialTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialer := net.Dialer{Timeout: timeout}
	var lastErr error
	for _, addr := range addrs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// CheckPort denies every port unless it appears in the explicit allowlist.
func (p Policy) CheckPort(port uint16) error {
	if port == 0 {
		return refuse(RuleNever, "invalid target port")
	}
	for _, allowed := range p.AllowedPorts {
		if port == allowed {
			return nil
		}
	}
	return refuse(RulePort, "target port is not permitted by the network policy")
}

// ParsePrefixes parses a comma-separated list of CIDRs or single IP addresses.
// An empty string yields no prefixes.
func ParsePrefixes(list string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(item); err == nil {
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("%q is not a valid CIDR or IP address", item)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}

func parseLiteral(host string) (netip.Addr, bool) {
	host = strings.TrimSpace(host)
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr, true
}
