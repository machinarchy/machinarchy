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

// loadHTTP reads the API listener settings (AUDIT S-10).
func loadHTTP(get func(string, ...string) string) (HTTPConfig, error) {
	var h HTTPConfig
	// CORS_ALLOWED_ORIGINS is the setting's earlier, unprefixed name.
	rawOrigins := get("MACHINARCHY_CORS_ALLOWED_ORIGINS", GetEnv("CORS_ALLOWED_ORIGINS"))
	origins, err := ParseCORSOrigins(rawOrigins)
	if err != nil {
		return HTTPConfig{}, err
	}
	// Production requires origins, but only where the API is served: the
	// API server checks it, so a Control Manager process does not need them.
	h.CORSAllowedOrigins = origins

	for _, raw := range strings.Split(get("MACHINARCHY_TRUSTED_PROXIES", ""), ",") {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			addr, addrErr := netip.ParseAddr(raw)
			if addrErr != nil {
				return HTTPConfig{}, fmt.Errorf("MACHINARCHY_TRUSTED_PROXIES: %q is not an IP address or CIDR", raw)
			}
			prefix = netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen())
		}
		if prefix.Bits() == 0 {
			return HTTPConfig{}, fmt.Errorf("MACHINARCHY_TRUSTED_PROXIES: %q trusts every address; list the proxies' own addresses", raw)
		}
		h.TrustedProxies = append(h.TrustedProxies, prefix.Masked())
	}

	rps, err := strconv.ParseFloat(get("MACHINARCHY_RATE_LIMIT_RPS", strconv.Itoa(DefaultRateLimitRPS)), 64)
	if err != nil {
		return HTTPConfig{}, errRateLimitRPS
	}
	h.RateLimitRPS = rps
	if h.RateLimitBurst, err = strconv.Atoi(get("MACHINARCHY_RATE_LIMIT_BURST", strconv.Itoa(DefaultRateLimitBurst))); err != nil {
		return HTTPConfig{}, errRateLimitBurst
	}
	if h.MaxBodyBytes, err = strconv.ParseInt(get("MACHINARCHY_HTTP_MAX_BODY_BYTES", strconv.Itoa(DefaultMaxBodyBytes)), 10, 64); err != nil {
		return HTTPConfig{}, errMaxBodyBytes
	}
	if h.RequestTimeout, err = parseDurationBounds(get("MACHINARCHY_HTTP_REQUEST_TIMEOUT", DefaultHTTPRequestTimeout.String()),
		"MACHINARCHY_HTTP_REQUEST_TIMEOUT", false); err != nil {
		return HTTPConfig{}, err
	}
	return h, nil
}

var (
	errRateLimitRPS   = errors.New("MACHINARCHY_RATE_LIMIT_RPS must be a number between 0.1 and 100000")
	errRateLimitBurst = errors.New("MACHINARCHY_RATE_LIMIT_BURST must be a number between 1 and 100000")
	errMaxBodyBytes   = errors.New("MACHINARCHY_HTTP_MAX_BODY_BYTES must be a number of bytes between 1024 and 67108864")
)

// Validate checks the ranges of the limits. It judges the values as given:
// a loaded config always has them set, and 0 is out of range.
func (h HTTPConfig) Validate() error {
	if h.RateLimitRPS < 0.1 || h.RateLimitRPS > 100000 {
		return errRateLimitRPS
	}
	if h.RateLimitBurst < 1 || h.RateLimitBurst > 100000 {
		return errRateLimitBurst
	}
	if h.MaxBodyBytes < 1024 || h.MaxBodyBytes > 64<<20 {
		return errMaxBodyBytes
	}
	if h.RequestTimeout < time.Second || h.RequestTimeout > MaxHTTPRequestTimeout {
		return errors.New("MACHINARCHY_HTTP_REQUEST_TIMEOUT must be between 1s and 5m")
	}
	return nil
}

// ParseCORSOrigins parses a comma-separated list of explicit http(s)
// origins; "" gives none.
func ParseCORSOrigins(raw string) ([]string, error) {
	var origins []string
	for _, origin := range strings.Split(raw, ",") {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		parsed, err := url.Parse(origin)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
			parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, fmt.Errorf("invalid CORS origin %q; provide explicit http:// or https:// origins", origin)
		}
		origins = append(origins, origin)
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

func validateListenAddr(address string) error {
	_, rawPort, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("MACHINARCHY_LISTEN_ADDR must map perfectly as a host:port value configuration blueprint (e.g., :8080)")
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("MACHINARCHY_LISTEN_ADDR port configuration out of structural boundaries [1-65535]")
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
	// apiAddress was validated before this is called.
	if _, apiPort, err := net.SplitHostPort(apiAddress); err == nil && rawPort == apiPort {
		return errors.New("MACHINARCHY_METRICS_LISTEN_ADDR must use a different port from MACHINARCHY_LISTEN_ADDR; to serve /metrics on the API port, set it to api")
	}
	return nil
}
