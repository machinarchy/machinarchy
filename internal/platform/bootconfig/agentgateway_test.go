package bootconfig

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadAgentGateway covers the agent gateway settings: off by default,
// key material only from 0600 files, TLS required in production.
func TestLoadAgentGateway(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	seed := write("seed", base64.StdEncoding.EncodeToString(make([]byte, 32)), 0o600)
	token := write("token", strings.Repeat("t", 40), 0o600)
	open := write("open-seed", base64.StdEncoding.EncodeToString(make([]byte, 32)), 0o644)
	short := write("short-token", "short", 0o600)

	setCommonEnv(t)
	cfg, err := Load()
	if err != nil || cfg.AgentGateway.Enabled() {
		t.Fatalf("default = %+v, %v; want disabled", cfg.AgentGateway, err)
	}

	valid := map[string]string{
		"MACHINARCHY_AGENT_GATEWAY_ENABLED":               "true",
		"MACHINARCHY_BROKER_ENGINE":                       "nats",
		"MACHINARCHY_BROKER_NATS_URL":                     "nats://127.0.0.1:4222",
		"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE":      seed,
		"MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE": token,
	}
	for name, tc := range map[string]struct {
		override map[string]string
		ok       bool
	}{
		"valid":               {nil, true},
		"database delivery":   {map[string]string{"MACHINARCHY_BROKER_ENGINE": "", "MACHINARCHY_BROKER_NATS_URL": ""}, true},
		"not a boolean":       {map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENABLED": "yes please"}, false},
		"engine, gateway off": {map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENABLED": "false"}, false},
		"bad scheme":          {map[string]string{"MACHINARCHY_BROKER_NATS_URL": "http://x:4222"}, false},
		"credentials in url":  {map[string]string{"MACHINARCHY_BROKER_NATS_URL": "nats://u:p@x:4222"}, false},
		"no key file":         {map[string]string{"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE": ""}, true},
		"world-readable key":  {map[string]string{"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE": open}, false},
		"short token":         {map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE": short}, false},
		"no shared token":     {map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE": ""}, true},
		"heartbeat too long":  {map[string]string{"MACHINARCHY_AGENT_GATEWAY_HEARTBEAT": "40s"}, false},
		"cert without key":    {map[string]string{"MACHINARCHY_BROKER_NATS_CERT_FILE": "/c"}, false},
		"custom lease":        {map[string]string{"MACHINARCHY_AGENT_GATEWAY_LEASE_TTL": "2m", "MACHINARCHY_AGENT_GATEWAY_HEARTBEAT": "30s"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			setCommonEnv(t)
			for k, v := range valid {
				t.Setenv(k, v)
			}
			for k, v := range tc.override {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if (err == nil) != tc.ok {
				t.Fatalf("Load() error = %v, want ok=%v", err, tc.ok)
			}
			// The key file is optional since Phase 16 (imported once).
			wantSeed := 32
			if v, set := tc.override["MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE"]; set && v == "" {
				wantSeed = 0
			}
			if tc.ok && (!cfg.AgentGateway.Enabled() || len(cfg.AgentGateway.SigningKeySeed) != wantSeed) {
				t.Fatalf("gateway config = %+v", cfg.AgentGateway)
			}
		})
	}

	t.Run("production requires TLS", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_ENVIRONMENT", "production")
		t.Setenv("MACHINARCHY_ENCRYPTION_SECRET", "abcdef0123456789abcdef0123456789")
		for k, v := range valid {
			t.Setenv(k, v)
		}
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "TLS") {
			t.Fatalf("plain NATS in production: %v", err)
		}
		t.Setenv("MACHINARCHY_BROKER_NATS_URL", "tls://nats.example:4222")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "controller's own NATS credential") {
			t.Fatalf("production NATS without a credential: %v", err)
		}
		t.Setenv("MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE", write("prod-creds", "creds", 0o600))
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "development only") {
			t.Fatalf("shared enrolment token in production: %v", err)
		}
		t.Setenv("MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE", "")
		if _, err := Load(); err != nil {
			t.Fatalf("tls:// with the controller credential in production: %v", err)
		}
	})

	// Settings of the per-agent credential are refused, gateway on or off
	// (ADR-082).
	for _, key := range []string{
		"MACHINARCHY_BROKER_NATS_ACCOUNT",
		"MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE",
		"MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL",
	} {
		t.Run("removed "+key, func(t *testing.T) {
			setCommonEnv(t)
			t.Setenv(key, "x")
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), key+" was removed") {
				t.Fatalf("Load() error = %v, want %s refused", err, key)
			}
		})
	}
}

// TestLoadAgentGatewayGRPC covers the agent-facing gRPC listener (ADR-059):
// off by default, certificate and key together, TLS required in production.
func TestLoadAgentGatewayGRPC(t *testing.T) {
	dir := t.TempDir()
	token := filepath.Join(dir, "token")
	if err := os.WriteFile(token, []byte(strings.Repeat("t", 40)), 0o600); err != nil {
		t.Fatal(err)
	}
	base := map[string]string{
		"MACHINARCHY_AGENT_GATEWAY_ENABLED":               "true",
		"MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE": token,
	}
	for name, tc := range map[string]struct {
		env  map[string]string
		ok   bool
		addr string
	}{
		"off by default":    {nil, true, ""},
		"tls without files": {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":8443"}, true, ":8443"},
		"plain in dev":      {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":8443", "MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT": "true"}, true, ":8443"},
		"plaintext typo":    {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":8443", "MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT": "yes please"}, false, ""},
		"plaintext no addr": {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT": "true"}, false, ""},
		"plaintext files":   {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":8443", "MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT": "true", "MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE": "/c", "MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE": "/k"}, false, ""},
		"tls":               {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":8443", "MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE": "/c", "MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE": "/k"}, true, ":8443"},
		"cert without key":  {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":8443", "MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE": "/c"}, false, ""},
		"cert without addr": {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE": "/c", "MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE": "/k"}, false, ""},
		"bad address":       {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": "nope"}, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			setCommonEnv(t)
			for k, v := range base {
				t.Setenv(k, v)
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if (err == nil) != tc.ok {
				t.Fatalf("Load() error = %v, want ok=%v", err, tc.ok)
			}
			if tc.ok && cfg.AgentGateway.GRPCAddr != tc.addr {
				t.Fatalf("GRPCAddr = %q, want %q", cfg.AgentGateway.GRPCAddr, tc.addr)
			}
		})
	}
	// Production refuses a plaintext listener.
	err := func() error {
		cfg := AgentGatewayConfig{}
		get := func(key string, _ ...string) string {
			switch key {
			case "MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR":
				return ":8443"
			case "MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT":
				return "true"
			}
			return ""
		}
		if err := readAgentGRPC(&cfg, get); err != nil {
			return err
		}
		return cfg.validateGRPC(Production)
	}()
	if err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("production plaintext gRPC = %v, want a TLS error", err)
	}
}

// TestClientCertDefault covers ADR-100 (D16): an unset client certificate mode
// is required in production when the gRPC listener is served, optional
// otherwise; an explicit value always wins.
func TestClientCertDefault(t *testing.T) {
	read := func(value string) AgentGatewayConfig {
		cfg := AgentGatewayConfig{On: true}
		readAgentGRPC(&cfg, func(key string, _ ...string) string {
			switch key {
			case "MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT":
				return value
			case "MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR":
				return ":8443"
			}
			return ""
		})
		return cfg
	}
	for name, tc := range map[string]struct {
		cfg  AgentGatewayConfig
		env  Environment
		want string
	}{
		"production unset":         {read(""), Production, ClientCertRequired},
		"production explicit":      {read(ClientCertOptional), Production, ClientCertOptional},
		"development unset":        {read(""), Development, ClientCertOptional},
		"development explicit":     {read(ClientCertRequired), Development, ClientCertRequired},
		"production listener off":  {AgentGatewayConfig{On: true}, Production, ClientCertOptional},
		"production gateway off":   {AgentGatewayConfig{}, Production, ""},
		"production unknown stays": {read("never"), Production, "never"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.cfg.WithClientCertDefault(tc.env).GRPCClientCert; got != tc.want {
				t.Fatalf("GRPCClientCert = %q, want %q", got, tc.want)
			}
		})
	}
	// Required works with the certificate the server makes itself, and not
	// without TLS.
	cfg := read("").WithClientCertDefault(Production)
	if err := cfg.validateGRPC(Production); err != nil {
		t.Fatalf("production default without TLS files = %v, want nil", err)
	}
	cfg.GRPCPlaintext = true
	if err := cfg.validateGRPC(Development); err == nil || !strings.Contains(err.Error(), "CLIENT_CERT=required") {
		t.Fatalf("required without TLS = %v, want an error", err)
	}
}

func TestAgentGRPCConnectionLimits(t *testing.T) {
	read := func(total, perAddress string) (AgentGatewayConfig, error) {
		cfg := AgentGatewayConfig{On: true}
		err := readAgentGRPC(&cfg, func(key string, _ ...string) string {
			switch key {
			case "MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS":
				return total
			case "MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS_PER_ADDRESS":
				return perAddress
			}
			return ""
		})
		return cfg, err
	}
	if cfg, err := read("", ""); err != nil || cfg.GRPCMaxConnections != 0 || cfg.GRPCMaxConnectionsPerAddress != 0 {
		t.Fatalf("unset = %d %d %v", cfg.GRPCMaxConnections, cfg.GRPCMaxConnectionsPerAddress, err)
	}
	if cfg, err := read("20000", "5000"); err != nil || cfg.GRPCMaxConnections != 20000 || cfg.GRPCMaxConnectionsPerAddress != 5000 {
		t.Fatalf("set = %d %d %v", cfg.GRPCMaxConnections, cfg.GRPCMaxConnectionsPerAddress, err)
	}
	for _, bad := range []string{"0", "-1", "many"} {
		if _, err := read(bad, ""); err == nil {
			t.Errorf("total %q accepted", bad)
		}
		if _, err := read("", bad); err == nil {
			t.Errorf("per address %q accepted", bad)
		}
	}
}

// The address for agents (ADR-135 §2): the setting, else the name in the
// public URL with the port for agents, else none.
func TestAgentGatewayURL(t *testing.T) {
	base := map[string]string{
		"MACHINARCHY_AGENT_GATEWAY_ENABLED":   "true",
		"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":9443",
	}
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
		ok   bool
	}{
		"nothing set":             {nil, "", true},
		"setting":                 {map[string]string{"MACHINARCHY_AGENT_GATEWAY_URL": "https://agents.example.com:8443/", "MACHINARCHY_PUBLIC_URL": "https://ops.example.com"}, "https://agents.example.com:8443", true},
		"public url without mail": {map[string]string{"MACHINARCHY_PUBLIC_URL": "https://ops.example.com:8443/machinarchy"}, "https://ops.example.com:9443", true},
		"IPv6":                    {map[string]string{"MACHINARCHY_PUBLIC_URL": "https://[2001:db8::1]"}, "https://[2001:db8::1]:9443", true},
		"plaintext port":          {map[string]string{"MACHINARCHY_PUBLIC_URL": "http://ops.example.com", "MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT": "true"}, "http://ops.example.com:9443", true},
		"unusable public url":     {map[string]string{"MACHINARCHY_PUBLIC_URL": "ops.example.com"}, "", true},
		"no port for agents":      {map[string]string{"MACHINARCHY_PUBLIC_URL": "https://ops.example.com", "MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ""}, "", true},
		"gateway off":             {map[string]string{"MACHINARCHY_PUBLIC_URL": "https://ops.example.com", "MACHINARCHY_AGENT_GATEWAY_ENABLED": "false"}, "", true},
		"path":                    {map[string]string{"MACHINARCHY_AGENT_GATEWAY_URL": "https://agents.example.com/x"}, "", false},
		"credentials":             {map[string]string{"MACHINARCHY_AGENT_GATEWAY_URL": "https://u:p@agents.example.com"}, "", false},
		"no scheme":               {map[string]string{"MACHINARCHY_AGENT_GATEWAY_URL": "agents.example.com:9443"}, "", false},
		"shell characters":        {map[string]string{"MACHINARCHY_AGENT_GATEWAY_URL": "https://a;reboot"}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			setCommonEnv(t)
			for _, key := range []string{"MACHINARCHY_AGENT_GATEWAY_URL", "MACHINARCHY_PUBLIC_URL", "MACHINARCHY_SMTP_HOST", "MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT"} {
				t.Setenv(key, "")
			}
			for k, v := range base {
				t.Setenv(k, v)
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if (err == nil) != tc.ok {
				t.Fatalf("Load() error = %v, want ok=%v", err, tc.ok)
			}
			if tc.ok && cfg.AgentGateway.URL != tc.want {
				t.Fatalf("URL = %q, want %q", cfg.AgentGateway.URL, tc.want)
			}
		})
	}
	// Production takes agents over TLS only.
	cfg := AgentGatewayConfig{On: true, URL: "http://ops.example.com:9443", Heartbeat: DefaultAgentHeartbeat, LeaseTTL: DefaultAgentLeaseTTL}
	if err := cfg.Validate(Production); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http in production = %v", err)
	}
}
