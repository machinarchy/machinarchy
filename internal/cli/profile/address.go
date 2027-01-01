package profile

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// ASCIIName turns a name in other letters or dots into the ASCII one that is
// connected to. Package api, the only one that speaks HTTP, sets it; without it
// such a name is refused.
var ASCIIName = func(string) (string, error) {
	return "", errors.New("the name cannot be read as a host name")
}

// dialled is the host and port of an address as a connection reads them, so
// that no other writing of a saved address passes for another server: a name in
// other letters or dots is turned into ASCII, and a port is a number, so that
// 0443 is 443. What cannot be read is an error.
func dialled(address *url.URL) (host, port string, err error) {
	host, port = address.Hostname(), address.Port()
	if !isASCII(host) {
		if host, err = ASCIIName(host); err != nil {
			return "", "", err
		}
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().String()
	} else if endsInNumber(host) {
		return "", "", errors.New("write the IP address as four numbers without leading zeros, such as 192.168.1.20")
	}
	if port == "" {
		return host, map[string]string{"http": "80", "https": "443"}[strings.ToLower(address.Scheme)], nil
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return "", "", err
	}

	return host, strconv.FormatUint(number, 10), nil
}

// endsInNumber tells an IP address in an old writing, such as 127.1 or
// 0x7f000001: systems connect to it, but it cannot be compared here. No name
// ends in a number.
func endsInNumber(host string) bool {
	last := host[strings.LastIndex(host, ".")+1:]
	digits, hex := strings.CutPrefix(last, "0x")
	if hex {
		return strings.Trim(digits, "0123456789abcdef") == ""
	}

	return strings.Trim(last, "0123456789") == ""
}

func isASCII(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII })
}

// SameServer reports whether two addresses are one server: a name in capitals
// or with a dot at its end, the port of https written out, or an IPv4 address
// written as IPv6 do not make another one. A saved server is never asked about
// again (ADR-136 §5), so another spelling must not make it look new.
func SameServer(a, b string) bool { return canonical(a, true) == canonical(b, true) }

// SameAddress is SameServer without the path: the scheme, host and port, which
// is what a certificate is for.
func SameAddress(a, b string) bool { return canonical(a, false) == canonical(b, false) }

func canonical(raw string, withPath bool) string {
	address, err := url.Parse(raw)
	if err != nil {
		return strings.ToLower(raw)
	}
	host, port, err := dialled(address)
	if err != nil {
		return strings.ToLower(raw) // ValidateServer refuses it before it is used
	}
	server := strings.ToLower(address.Scheme) + "://" + net.JoinHostPort(host, port)
	if withPath {
		server += strings.TrimRight(address.Path, "/")
	}

	return server
}

// SavedAt finds the saved server with this address. Older CLIs could save one
// address twice; then it is the one with a pin, else the first by name.
func (s *Store) SavedAt(address string) (name string, server Server, ok bool) {
	for _, candidate := range s.ServerNames() {
		saved := s.doc.Servers[candidate]
		if SameServer(saved.URL, address) && (!ok || saved.CAOnly && !server.CAOnly) {
			name, server, ok = candidate, saved, true
		}
	}

	return name, server, ok
}

// PinnedAt finds the saved server whose authority counts alone at the scheme,
// host and port of address (ADR-136 §5): the one with the same path, else the
// first by name.
func (s *Store) PinnedAt(address string) (name string, server Server, ok bool) {
	for _, candidate := range s.ServerNames() {
		saved := s.doc.Servers[candidate]
		if !saved.CAOnly || !SameAddress(saved.URL, address) {
			continue
		}
		if SameServer(saved.URL, address) {
			return candidate, saved, true
		}
		if !ok {
			name, server, ok = candidate, saved, true
		}
	}

	return name, server, ok
}
