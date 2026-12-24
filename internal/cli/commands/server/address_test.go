package server

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"testing"
)

func TestParseAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"localhost": loopback, "127.0.0.1": loopback, "http://localhost/": loopback, "::1": loopback, "a.localhost": loopback,
		"192.168.1.20": "192.168.1.20", "https://M.Example.com/": "m.example.com", " box ": "box", "m.example.com.": "m.example.com",
	} {
		if got, err := parseAddress(raw); err != nil || got != want {
			t.Errorf("parseAddress(%q) = %q, %v, want %q", raw, got, err, want)
		}
	}
	// Nothing that could end a line of .env or of the Caddyfile gets through.
	for _, raw := range []string{
		"", "https://", "a b", "a\nINSTALL_TLS=x", "{$X}", "a}", "$(id)", "*.example.com", "m.example.com:8443", "m.example.com/x",
		"300.1.1.1", "0.0.0.0", "224.0.0.1", "255.255.255.255", "2001:db8::1", "-a.example", "a..b", strings.Repeat("a", 64), strings.Repeat("a.", 130) + "a",
	} {
		if got, err := parseAddress(raw); err == nil {
			t.Errorf("parseAddress(%q) = %q, want an error", raw, got)
		}
	}
}

func TestNeedsOwnAuthority(t *testing.T) {
	names := map[string][]string{
		"public.example.com": {"203.0.113.7"}, "inner.example.com": {"10.0.0.5"}, "both.example.com": {"10.0.0.5", "203.0.113.7"},
	}
	pc := computer{lookup: func(_ context.Context, name string) ([]netip.Addr, error) {
		var found []netip.Addr
		for _, ip := range names[name] {
			found = append(found, netip.MustParseAddr(ip))
		}
		if found == nil {
			return nil, errors.New("no such host")
		}

		return found, nil
	}}
	for address, want := range map[string][2]bool{
		"10.0.0.5": {true, false}, "203.0.113.7": {true, false}, "box": {true, false}, "box.local": {true, false}, "box.lan": {true, false},
		"public.example.com": {false, false}, "both.example.com": {false, false}, "inner.example.com": {true, false}, "new.example.com": {false, true},
	} {
		if own, unknown := needsOwnAuthority(context.Background(), pc, address); own != want[0] || unknown != want[1] {
			t.Errorf("needsOwnAuthority(%s) = %v, %v, want %v", address, own, unknown, want)
		}
	}
}

func TestOlderThan(t *testing.T) {
	for version, want := range map[string]bool{
		"2.23.0": true, "v2.9.9": true, "1.29.2": true, "2.23": true,
		"2.23.1": false, "v2.23.1-desktop.1": false, "2.24.0+ds1": false, "5.7.1": false, "dev": false,
	} {
		if got := olderThan(version, minCompose); got != want {
			t.Errorf("olderThan(%s) = %v", version, got)
		}
	}
}

func TestPortTaken(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if !portTaken(context.Background(), port) {
		t.Error("a port that is in use counts as free")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if portTaken(context.Background(), port) {
		t.Error("a free port counts as taken")
	}
	// Only the systems that can run a server know it.
	if (runtime.GOOS == "linux" || runtime.GOOS == "darwin") && freeSpace(t.TempDir()) == 0 {
		t.Error("the free space is unknown")
	}
}
