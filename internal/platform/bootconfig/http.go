package bootconfig

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// HTTPConfig holds the API listener's request handling settings (AUDIT
// S-10). A zero value means the defaults; the API server requires
// CORSAllowedOrigins in production.
type HTTPConfig struct {
	// CORSAllowedOrigins are the browser origins allowed to call the API
	// (MACHINARCHY_CORS_ALLOWED_ORIGINS).
	CORSAllowedOrigins []string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is
	// believed (MACHINARCHY_TRUSTED_PROXIES). Empty: the peer address is the
	// client.
	TrustedProxies []netip.Prefix
	// RateLimitRPS and RateLimitBurst size each client's token bucket
	// (MACHINARCHY_RATE_LIMIT_RPS, MACHINARCHY_RATE_LIMIT_BURST).
	RateLimitRPS   float64
	RateLimitBurst int
	// MaxBodyBytes caps a request body (MACHINARCHY_HTTP_MAX_BODY_BYTES).
	MaxBodyBytes int64
	// RequestTimeout bounds one /api request (MACHINARCHY_HTTP_REQUEST_TIMEOUT).
	RequestTimeout time.Duration
}

// HTTP defaults.
const (
	DefaultRateLimitRPS       = 20
	DefaultRateLimitBurst     = 30
	DefaultMaxBodyBytes       = 1 << 20
	DefaultHTTPRequestTimeout = 25 * time.Second
	// MaxHTTPRequestTimeout keeps the deadline under the listener's write
	// timeout, which is derived from it.
	MaxHTTPRequestTimeout = 5 * time.Minute
)

// DevelopmentCORSOrigins are allowed outside production when none are set:
// the web console's dev server.
var DevelopmentCORSOrigins = []string{"http://localhost:5173", "http://127.0.0.1:5173"}

// StatementTimeout is the database statement limit for this request
// deadline: 5 s less, so the database gives up before the response is
// abandoned, and never below half the deadline (AUDIT Q-20).
func (h HTTPConfig) StatementTimeout() time.Duration {
	deadline := h.WithDefaults().RequestTimeout
	return max(deadline-5*time.Second, deadline/2)
}

// LockTimeout is the longest wait for a database lock: half the statement
// limit, so that a request stuck behind another one gives its connection back
// early and the answer can still say why.
func (h HTTPConfig) LockTimeout() time.Duration { return h.StatementTimeout() / 2 }

// WithDefaults fills unset fields with the defaults.
func (h HTTPConfig) WithDefaults() HTTPConfig {
	if h.RateLimitRPS == 0 {
		h.RateLimitRPS = DefaultRateLimitRPS
	}
	if h.RateLimitBurst == 0 {
		h.RateLimitBurst = DefaultRateLimitBurst
	}
	if h.MaxBodyBytes == 0 {
		h.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if h.RequestTimeout == 0 {
		h.RequestTimeout = DefaultHTTPRequestTimeout
	}
	return h
}

// loadHTTP reads the API listener settings (AUDIT S-10). Production requires
// origins, but only where the API is served (servesAPI): a Control Manager
// process does not need them.
func (c *Config) loadHTTP(get getter, servesAPI bool) error {
	h := HTTPConfig{}.WithDefaults()
	var wrong Mistakes
	// CORS_ALLOWED_ORIGINS is the setting's earlier, unprefixed name.
	origins, err := ParseCORSOrigins(get("MACHINARCHY_CORS_ALLOWED_ORIGINS", GetEnv("CORS_ALLOWED_ORIGINS")))
	if err == nil && servesAPI && c.Environment == Production && len(origins) == 0 {
		err = errors.New("MACHINARCHY_CORS_ALLOWED_ORIGINS is required in production: the addresses at which browsers open this server, such as https://machinarchy.example.com")
	}
	wrong.add(err)
	h.CORSAllowedOrigins = origins
	h.TrustedProxies, err = parseTrustedProxies(get("MACHINARCHY_TRUSTED_PROXIES", ""))
	wrong.add(err)

	// A value that cannot be read leaves the default, so Validate names only
	// what is out of range.
	if rps, err := strconv.ParseFloat(get("MACHINARCHY_RATE_LIMIT_RPS", strconv.Itoa(DefaultRateLimitRPS)), 64); err != nil {
		wrong.add(errRateLimitRPS)
	} else {
		h.RateLimitRPS = rps
	}
	if burst, err := strconv.Atoi(get("MACHINARCHY_RATE_LIMIT_BURST", strconv.Itoa(DefaultRateLimitBurst))); err != nil {
		wrong.add(errRateLimitBurst)
	} else {
		h.RateLimitBurst = burst
	}
	if size, err := strconv.ParseInt(get("MACHINARCHY_HTTP_MAX_BODY_BYTES", strconv.Itoa(DefaultMaxBodyBytes)), 10, 64); err != nil {
		wrong.add(errMaxBodyBytes)
	} else {
		h.MaxBodyBytes = size
	}
	if timeout, err := time.ParseDuration(get("MACHINARCHY_HTTP_REQUEST_TIMEOUT", DefaultHTTPRequestTimeout.String())); err != nil {
		wrong.add(errRequestTimeout)
	} else {
		h.RequestTimeout = timeout
	}
	wrong.add(h.Validate())
	c.HTTP = h
	return wrong.err()
}

// parseTrustedProxies parses a comma-separated list of addresses and CIDRs.
func parseTrustedProxies(list string) ([]netip.Prefix, error) {
	var proxies []netip.Prefix
	var wrong Mistakes
	for _, raw := range strings.Split(list, ",") {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			addr, addrErr := netip.ParseAddr(raw)
			if addrErr != nil {
				wrong.add(fmt.Errorf("MACHINARCHY_TRUSTED_PROXIES: %q is not an IP address or CIDR", raw))
				continue
			}
			prefix = netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen())
		}
		if prefix.Bits() == 0 {
			wrong.add(fmt.Errorf("MACHINARCHY_TRUSTED_PROXIES: %q trusts every address; list the proxies' own addresses", raw))
			continue
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, wrong.err()
}

var (
	errRateLimitRPS   = errors.New("MACHINARCHY_RATE_LIMIT_RPS must be a number between 0.1 and 100000")
	errRateLimitBurst = errors.New("MACHINARCHY_RATE_LIMIT_BURST must be a number between 1 and 100000")
	errMaxBodyBytes   = errors.New("MACHINARCHY_HTTP_MAX_BODY_BYTES must be a number of bytes between 1024 and 67108864")
	errRequestTimeout = errors.New("MACHINARCHY_HTTP_REQUEST_TIMEOUT must be a duration from 1s to 5m, " + writtenLike)
)

// Validate checks the ranges of the limits. It judges the values as given:
// a loaded config always has them set, and 0 is out of range.
func (h HTTPConfig) Validate() error {
	var wrong Mistakes
	if h.RateLimitRPS < 0.1 || h.RateLimitRPS > 100000 {
		wrong.add(errRateLimitRPS)
	}
	if h.RateLimitBurst < 1 || h.RateLimitBurst > 100000 {
		wrong.add(errRateLimitBurst)
	}
	if h.MaxBodyBytes < 1024 || h.MaxBodyBytes > 64<<20 {
		wrong.add(errMaxBodyBytes)
	}
	if h.RequestTimeout < time.Second || h.RequestTimeout > MaxHTTPRequestTimeout {
		wrong.add(errRequestTimeout)
	}
	return wrong.err()
}

// ParseCORSOrigins parses a comma-separated list of explicit http(s)
// origins; "" gives none. A refused one is named by its place, not shown: an
// address can hold a password.
func ParseCORSOrigins(raw string) ([]string, error) {
	var origins []string
	var wrong Mistakes
	for i, origin := range strings.Split(raw, ",") {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		parsed, err := url.Parse(origin)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
			parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			wrong.add(fmt.Errorf("MACHINARCHY_CORS_ALLOWED_ORIGINS must list addresses such as https://machinarchy.example.com, with http:// or https:// and nothing after the host and port; entry %d is not one", i+1))
			continue
		}
		origins = append(origins, origin)
	}
	if len(wrong) > 0 {
		return nil, wrong
	}
	return origins, nil
}

// SecureCookies reports whether the session cookie is Secure. It is in
// production, unless browsers can open the server on its own computer only:
// every allowed origin is http:// to a loopback address and no proxy is
// trusted. WebKit drops a Secure cookie over plain HTTP, also from 127.0.0.1
// (ADR-120 §4).
func (c Config) SecureCookies() bool {
	if c.Environment != Production {
		return false
	}
	origins := c.HTTP.CORSAllowedOrigins
	return len(origins) == 0 || len(c.HTTP.TrustedProxies) > 0 || slices.ContainsFunc(origins, func(origin string) bool { return !isLoopbackHTTPOrigin(origin) })
}

func isLoopbackHTTPOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "http" {
		return false
	}
	if strings.EqualFold(parsed.Hostname(), "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(parsed.Hostname())
	return err == nil && addr.IsLoopback()
}

// loadListeners reads the addresses the server listens on and what it serves
// there. Operational endpoints on the public listener (AUDIT S-17): the API
// reference loads a third-party script and the spec maps every route, so both
// are off in production unless enabled. In production the API port serves no
// metrics either, unless MACHINARCHY_METRICS_LISTEN_ADDR says so.
func (c *Config) loadListeners(get getter) error {
	var wrong Mistakes
	var err error
	c.ListenAddr = get("MACHINARCHY_LISTEN_ADDR", ":8080")
	wrong.add(validateListenAddr(c.ListenAddr))
	c.APIDocsEnabled, err = boolSetting(get, "MACHINARCHY_API_DOCS_ENABLED", c.Environment == Development)
	wrong.add(err)
	c.MetricsListenAddr = get("MACHINARCHY_METRICS_LISTEN_ADDR", "")
	if address := c.MetricsAddr(); address != "" {
		wrong.add(validateMetricsListenAddr(address, c.ListenAddr))
	}
	c.PprofEnabled, err = boolSetting(get, "MACHINARCHY_PPROF_ENABLED", false)
	wrong.add(err)
	if c.PprofEnabled && c.MetricsAddr() == "" {
		wrong.add(errors.New("MACHINARCHY_PPROF_ENABLED requires MACHINARCHY_METRICS_LISTEN_ADDR with an address of its own: profiling is never served on the API listener"))
	}
	return wrong.err()
}

func validateListenAddr(address string) error {
	_, rawPort, err := net.SplitHostPort(address)
	port, convErr := strconv.Atoi(rawPort)
	if err != nil || convErr != nil || port < 1 || port > 65535 {
		return errors.New("MACHINARCHY_LISTEN_ADDR must be host:port with a port from 1 to 65535 (e.g. :8080)")
	}
	return nil
}

// MetricsOnAPIPort is the value of MACHINARCHY_METRICS_LISTEN_ADDR that keeps
// /metrics on the API port, where everybody who reaches the API can read it.
// For the Control Manager it means its own port, as when it is not set.
const MetricsOnAPIPort = "api"

// MetricsAddr is the address of the separate metrics listener; "" for none.
func (c Config) MetricsAddr() string {
	if c.MetricsListenAddr == MetricsOnAPIPort {
		return ""
	}
	return c.MetricsListenAddr
}

// ServeMetricsOnAPI reports whether the API port serves /metrics: when the
// setting asks for it, and in development also when it is not set.
func (c Config) ServeMetricsOnAPI() bool {
	return c.MetricsListenAddr == MetricsOnAPIPort || (c.MetricsListenAddr == "" && c.Environment == Development)
}

func validateMetricsListenAddr(address, apiAddress string) error {
	_, rawPort, err := net.SplitHostPort(address)
	port, convErr := strconv.Atoi(rawPort)
	if err != nil || convErr != nil || port < 1 || port > 65535 {
		return errors.New("MACHINARCHY_METRICS_LISTEN_ADDR must be host:port with a port in 1-65535 (e.g. :9090), or api for the API port")
	}
	// An apiAddress without a port has a message of its own.
	if _, apiPort, err := net.SplitHostPort(apiAddress); err == nil && rawPort == apiPort {
		return errors.New("MACHINARCHY_METRICS_LISTEN_ADDR must use a different port from MACHINARCHY_LISTEN_ADDR; to serve /metrics on the API port, set it to api")
	}
	return nil
}
