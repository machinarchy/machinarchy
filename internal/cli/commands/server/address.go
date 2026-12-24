package server

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const (
	loopback    = "127.0.0.1"
	defaultPort = 8080
)

// site is where people open the server.
type site struct {
	// address is a name or an IPv4 address; loopback when only this computer
	// can open the server.
	address string
	// port is the port on loopback; 0 when other computers can open the
	// server, which is then on 443.
	port int
	// https says where the certificate comes from; "" with a port, and until
	// chooseHTTPS has decided.
	https string
	// proxyAddress is where the person's own proxy connects from; "" when it
	// is on this computer. proxyPort is where it finds the server.
	proxyAddress string
	proxyPort    int
}

// Values of https.
const (
	httpsPublic = "public"
	// httpsOwn: Caddy signs the certificate itself, because no public
	// authority can.
	httpsOwn         = "own"
	httpsCertificate = "certificate"
	httpsProxy       = "proxy"
)

func (s site) local() bool { return s.port != 0 }

func (s site) url() string {
	if s.local() {
		return "http://" + loopback + ":" + strconv.Itoa(s.port)
	}

	return "https://" + s.address
}

var hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// parseAddress reads what a person typed as the address of the server and
// returns a bare name or IPv4 address, or loopback for this computer only. The
// result is safe to put in .env and in the Caddyfile.
func parseAddress(raw string) (string, error) {
	address := strings.ToLower(strings.TrimSpace(raw))
	address = strings.TrimPrefix(strings.TrimPrefix(address, "https://"), "http://")
	address = strings.TrimSuffix(strings.TrimSuffix(address, "/"), ".")
	refuse := func(why string) (string, error) {
		return "", clierr.Usagef("%q cannot be the address of the server: %s", sanitize.Bounded(sanitize.Line(raw), 80), why)
	}

	if ip, err := netip.ParseAddr(address); err == nil {
		switch {
		case ip.IsLoopback():
			return loopback, nil
		case !ip.Is4():
			return refuse("give an IPv4 address or a name")
		case ip.IsUnspecified() || ip.IsMulticast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
			return refuse("it is not the address of one computer")
		}

		return ip.String(), nil
	}
	if address == "localhost" || strings.HasSuffix(address, ".localhost") {
		return loopback, nil
	}
	if strings.Contains(address, ":") {
		return refuse("leave out the port, the server uses 443")
	}
	last := address[strings.LastIndex(address, ".")+1:]
	if len(address) > 253 || !hostName.MatchString(address) || strings.Trim(last, "0123456789") == "" {
		return refuse("give a name such as machinarchy.example.com or an IPv4 address")
	}

	return address, nil
}

// innerSuffixes end names that no public authority signs a certificate for.
var innerSuffixes = []string{
	".local", ".internal", ".home.arpa", ".localdomain", ".lan", ".home", ".corp", ".intranet", ".private", ".test",
}

// isInner reports whether the address alone tells that no public authority
// signs a certificate for it.
func isInner(address string) bool {
	_, err := netip.ParseAddr(address)

	return err == nil || !strings.Contains(address, ".") ||
		slices.ContainsFunc(innerSuffixes, func(suffix string) bool { return strings.HasSuffix(address, suffix) })
}

// needsOwnAuthority reports whether no public certificate is possible for the
// address: an IP address, or a name that only the own network knows. unknown is
// set when the name leads nowhere yet.
func needsOwnAuthority(ctx context.Context, pc computer, address string) (own, unknown bool) {
	if isInner(address) {
		return true, false
	}
	found, err := pc.lookup(ctx, address)
	if err != nil || len(found) == 0 {
		return false, true
	}

	return !slices.ContainsFunc(found, func(ip netip.Addr) bool {
		ip = ip.Unmap()

		return !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()
	}), false
}
