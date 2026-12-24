package bootconfig

import (
	"net/netip"
	"testing"
)

// ADR-120 §4: production uses the plain session cookie only when browsers can
// open the server on its own computer and nowhere else. Anything doubtful
// keeps the Secure cookie.
func TestSecureCookies(t *testing.T) {
	proxy := []netip.Prefix{netip.MustParsePrefix("10.0.0.1/32")}
	for name, tc := range map[string]struct {
		environment Environment
		origins     string
		proxies     []netip.Prefix
		want        bool
	}{
		"development":             {Development, "https://console.example.com", nil, false},
		"this computer":           {Production, "http://127.0.0.1:8080,http://localhost:8080", nil, false},
		"IPv6 and other loopback": {Production, "http://[::1]:8080,http://127.0.0.2,HTTP://LocalHost", nil, false},
		"public name":             {Production, "https://console.example.com", nil, true},
		"one public name more":    {Production, "http://127.0.0.1:8080,https://console.example.com", nil, true},
		"one inner address more":  {Production, "http://localhost:8080,http://192.168.1.5:8080", nil, true},
		"HTTPS on this computer":  {Production, "https://localhost:8443", nil, true},
		"behind a proxy":          {Production, "http://localhost:3000", proxy, true},
		"no origins":              {Production, "", nil, true},
		"looks like localhost":    {Production, "http://localhost.example.com", nil, true},
		"looks like loopback":     {Production, "http://127.0.0.1.example.com", nil, true},
		"every address":           {Production, "http://0.0.0.0:8080", nil, true},
	} {
		origins, err := ParseCORSOrigins(tc.origins)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cfg := Config{Environment: tc.environment, HTTP: HTTPConfig{CORSAllowedOrigins: origins, TrustedProxies: tc.proxies}}
		if got := cfg.SecureCookies(); got != tc.want {
			t.Errorf("%s: SecureCookies() = %v, want %v", name, got, tc.want)
		}
	}
}
