package profile

import (
	"net/url"
	"regexp"
	"strings"
)

// serverNamePattern is what a saved server may be called.
var serverNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// DefaultServerName derives a name for a server from its URL, for example
// "machinarchy-example-com" or "localhost-8080".
func DefaultServerName(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return "server"
	}

	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(parsed.Host) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false

			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}

	name := strings.Trim(b.String(), "-")
	if name == "" {
		return "server"
	}
	if len(name) > 63 {
		name = strings.TrimRight(name[:63], "-")
	}

	return name
}
