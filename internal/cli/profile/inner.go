package profile

import (
	"net/netip"
	"slices"
	"strings"
	"unicode"
)

// innerSuffixes end names that no public authority signs a certificate for.
var innerSuffixes = []string{
	".local", ".internal", ".home.arpa", ".localdomain", ".lan", ".home", ".corp", ".intranet", ".private", ".test",
}

// IsInner reports whether the address alone tells that no public authority
// signs a certificate for it: an IP address, a name without a dot, or a name
// that ends like one of an own network. DNS is not asked, because it can be
// forged.
func IsInner(address string) bool {
	if _, err := netip.ParseAddr(address); err == nil {
		return true
	}
	// Other scripts have dots and letters that a connection reads as ours:
	// "ops。example。com" is dialled as ops.example.com.
	if strings.ContainsFunc(address, func(r rune) bool { return r > unicode.MaxASCII }) {
		return false
	}
	name := strings.TrimSuffix(strings.ToLower(address), ".")

	return name != "" && (!strings.Contains(name, ".") ||
		slices.ContainsFunc(innerSuffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) }))
}
