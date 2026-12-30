package profile_test

import (
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

func TestIsInner(t *testing.T) {
	for address, want := range map[string]bool{
		"192.168.1.20": true, "203.0.113.5": true, "::1": true, "fe80::1%en0": true,
		"ops": true, "localhost": true, "ops.": true, "ops.lan": true, "OPS.LAN.": true,
		"a.home.arpa": true, "box.internal": true, "nas.local": true,
		"": false, "ops。example。com": false, "ops．example．com": false, "ｏｐｓ": false, "ops.example.com": false, "lan.example.com": false, "example.lan.com": false, "opslan.de": false,
	} {
		if got := profile.IsInner(address); got != want {
			t.Errorf("IsInner(%q) = %t, want %t", address, got, want)
		}
	}
}
