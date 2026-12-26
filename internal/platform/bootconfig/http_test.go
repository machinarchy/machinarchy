package bootconfig

import (
	"strings"
	"testing"
	"time"
)

func TestLoadOperationalEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name        string
		env         map[string]string
		wantDocs    bool
		wantMetrics string
		wantPprof   bool
		wantErr     string
	}{
		{name: "development serves docs", env: map[string]string{}, wantDocs: true},
		{name: "production hides docs", env: map[string]string{"MACHINARCHY_ENVIRONMENT": "production"}},
		{name: "production opt-in", env: map[string]string{"MACHINARCHY_ENVIRONMENT": "production", "MACHINARCHY_API_DOCS_ENABLED": "true"}, wantDocs: true},
		{name: "development opt-out", env: map[string]string{"MACHINARCHY_API_DOCS_ENABLED": "false"}},
		{name: "bad docs flag", env: map[string]string{"MACHINARCHY_API_DOCS_ENABLED": "maybe"}, wantErr: "MACHINARCHY_API_DOCS_ENABLED"},
		{name: "separate metrics listener", env: map[string]string{"MACHINARCHY_METRICS_LISTEN_ADDR": "127.0.0.1:9090"}, wantDocs: true, wantMetrics: "127.0.0.1:9090"},
		{name: "pprof off by default", env: map[string]string{"MACHINARCHY_METRICS_LISTEN_ADDR": "127.0.0.1:9090"}, wantDocs: true, wantMetrics: "127.0.0.1:9090"},
		{name: "pprof on the metrics listener", env: map[string]string{"MACHINARCHY_METRICS_LISTEN_ADDR": "127.0.0.1:9090", "MACHINARCHY_PPROF_ENABLED": "true"}, wantDocs: true, wantMetrics: "127.0.0.1:9090", wantPprof: true},
		{name: "pprof without a metrics listener", env: map[string]string{"MACHINARCHY_PPROF_ENABLED": "true"}, wantErr: "requires MACHINARCHY_METRICS_LISTEN_ADDR"},
		{name: "bad pprof flag", env: map[string]string{"MACHINARCHY_PPROF_ENABLED": "maybe"}, wantErr: "MACHINARCHY_PPROF_ENABLED"},
		{name: "metrics on the API port", env: map[string]string{"MACHINARCHY_METRICS_LISTEN_ADDR": ":8080"}, wantErr: "different port"},
		{name: "metrics kept on the API port", env: map[string]string{"MACHINARCHY_ENVIRONMENT": "production", "MACHINARCHY_METRICS_LISTEN_ADDR": "api"}, wantMetrics: "api"},
		{name: "pprof with the metrics on the API port", env: map[string]string{"MACHINARCHY_METRICS_LISTEN_ADDR": "api", "MACHINARCHY_PPROF_ENABLED": "true"}, wantErr: "requires MACHINARCHY_METRICS_LISTEN_ADDR"},
		{name: "metrics on another word", env: map[string]string{"MACHINARCHY_METRICS_LISTEN_ADDR": "API"}, wantErr: "MACHINARCHY_METRICS_LISTEN_ADDR"},
		{name: "metrics address without port", env: map[string]string{"MACHINARCHY_METRICS_LISTEN_ADDR": "localhost"}, wantErr: "MACHINARCHY_METRICS_LISTEN_ADDR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setCommonEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			cfg, err := Load()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Load() error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.APIDocsEnabled != tc.wantDocs || cfg.MetricsListenAddr != tc.wantMetrics || cfg.PprofEnabled != tc.wantPprof {
				t.Fatalf("docs=%v metrics=%q pprof=%v, want %v %q %v", cfg.APIDocsEnabled, cfg.MetricsListenAddr, cfg.PprofEnabled, tc.wantDocs, tc.wantMetrics, tc.wantPprof)
			}
		})
	}
}

// S-10 and the configuration inventory: the API listener's settings come
// from configuration, CORS included.
func TestLoadHTTPSettings(t *testing.T) {
	setCommonEnv(t)
	cfg, err := Load()
	want := HTTPConfig{RateLimitRPS: DefaultRateLimitRPS, RateLimitBurst: DefaultRateLimitBurst,
		MaxBodyBytes: DefaultMaxBodyBytes, RequestTimeout: DefaultHTTPRequestTimeout}
	if err != nil || len(cfg.HTTP.CORSAllowedOrigins) != 0 || len(cfg.HTTP.TrustedProxies) != 0 ||
		cfg.HTTP.RateLimitRPS != want.RateLimitRPS || cfg.HTTP.RateLimitBurst != want.RateLimitBurst ||
		cfg.HTTP.MaxBodyBytes != want.MaxBodyBytes || cfg.HTTP.RequestTimeout != want.RequestTimeout {
		t.Fatalf("defaults: %+v, %v", cfg.HTTP, err)
	}

	// The earlier unprefixed name still works; the prefixed one wins.
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://old.example")
	if cfg, err = Load(); err != nil || len(cfg.HTTP.CORSAllowedOrigins) != 1 || cfg.HTTP.CORSAllowedOrigins[0] != "https://old.example" {
		t.Fatalf("legacy CORS name: %v, %v", cfg.HTTP.CORSAllowedOrigins, err)
	}
	t.Setenv("MACHINARCHY_CORS_ALLOWED_ORIGINS", "https://console.example, http://localhost:5173")
	t.Setenv("MACHINARCHY_TRUSTED_PROXIES", "10.0.0.0/8, 192.0.2.7, ::ffff:198.51.100.1, 2001:db8::/32")
	t.Setenv("MACHINARCHY_RATE_LIMIT_RPS", "2.5")
	t.Setenv("MACHINARCHY_RATE_LIMIT_BURST", "7")
	t.Setenv("MACHINARCHY_HTTP_MAX_BODY_BYTES", "2097152")
	t.Setenv("MACHINARCHY_HTTP_REQUEST_TIMEOUT", "40s")
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	h := cfg.HTTP
	if len(h.CORSAllowedOrigins) != 2 || h.CORSAllowedOrigins[0] != "https://console.example" {
		t.Fatalf("origins = %v", h.CORSAllowedOrigins)
	}
	var proxies []string
	for _, p := range h.TrustedProxies {
		proxies = append(proxies, p.String())
	}
	if strings.Join(proxies, " ") != "10.0.0.0/8 192.0.2.7/32 198.51.100.1/32 2001:db8::/32" {
		t.Fatalf("trusted proxies = %v", proxies)
	}
	if h.RateLimitRPS != 2.5 || h.RateLimitBurst != 7 || h.MaxBodyBytes != 2<<20 || h.RequestTimeout != 40*time.Second {
		t.Fatalf("limits = %+v", h)
	}

	for key, bad := range map[string]string{
		"MACHINARCHY_CORS_ALLOWED_ORIGINS": "*",
		"MACHINARCHY_TRUSTED_PROXIES":      "0.0.0.0/0",
		"MACHINARCHY_RATE_LIMIT_RPS":       "0",
		"MACHINARCHY_RATE_LIMIT_BURST":     "-1",
		"MACHINARCHY_HTTP_MAX_BODY_BYTES":  "10",
		"MACHINARCHY_HTTP_REQUEST_TIMEOUT": "10m",
	} {
		setCommonEnv(t)
		t.Setenv(key, bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s=%s accepted", key, bad)
		}
	}
	setCommonEnv(t)
	t.Setenv("MACHINARCHY_TRUSTED_PROXIES", "proxy.internal")
	if _, err := Load(); err == nil {
		t.Error("a host name was accepted as a trusted proxy")
	}
}

func TestStatementTimeoutStaysBelowTheRequestDeadline(t *testing.T) {
	for _, c := range []struct{ request, want time.Duration }{
		{0, 20 * time.Second}, // default 25 s deadline
		{25 * time.Second, 20 * time.Second},
		{5 * time.Minute, 5*time.Minute - 5*time.Second},
		{6 * time.Second, 3 * time.Second},
		{time.Second, 500 * time.Millisecond},
	} {
		if got := (HTTPConfig{RequestTimeout: c.request}).StatementTimeout(); got != c.want {
			t.Errorf("request deadline %s: statement timeout %s, want %s", c.request, got, c.want)
		}
		if got := (HTTPConfig{RequestTimeout: c.request}).LockTimeout(); got != c.want/2 {
			t.Errorf("request deadline %s: lock timeout %s, want %s", c.request, got, c.want/2)
		}
	}
}
