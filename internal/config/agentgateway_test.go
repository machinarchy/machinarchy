package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nkeys"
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
		"MACHINARCHY_BROKER_ENGINE":                       "nats",
		"MACHINARCHY_BROKER_NATS_URL":                     "nats://127.0.0.1:4222",
		"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE":      seed,
		"MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE": token,
	}
	for name, tc := range map[string]struct {
		override map[string]string
		ok       bool
	}{
		"valid":              {nil, true},
		"bad scheme":         {map[string]string{"MACHINARCHY_BROKER_NATS_URL": "http://x:4222"}, false},
		"credentials in url": {map[string]string{"MACHINARCHY_BROKER_NATS_URL": "nats://u:p@x:4222"}, false},
		"no key file":        {map[string]string{"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE": ""}, true},
		"world-readable key": {map[string]string{"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE": open}, false},
		"short token":        {map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE": short}, false},
		"no shared token":    {map[string]string{"MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE": ""}, true},
		"heartbeat too long": {map[string]string{"MACHINARCHY_AGENT_GATEWAY_HEARTBEAT": "40s"}, false},
		"cert without key":   {map[string]string{"MACHINARCHY_BROKER_NATS_CERT_FILE": "/c"}, false},
		"custom lease":       {map[string]string{"MACHINARCHY_AGENT_GATEWAY_LEASE_TTL": "2m", "MACHINARCHY_AGENT_GATEWAY_HEARTBEAT": "30s"}, true},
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
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "development only") {
			t.Fatalf("shared enrolment token in production: %v", err)
		}
		t.Setenv("MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE", "")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "per-agent NATS credentials") {
			t.Fatalf("production without NATS account settings: %v", err)
		}
		account, signingSeed := natsAccountKeys(t)
		t.Setenv("MACHINARCHY_BROKER_NATS_ACCOUNT", account)
		t.Setenv("MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE", write("prod-signing", signingSeed, 0o600))
		cfg, err := Load()
		if err != nil {
			t.Fatalf("tls:// with NATS account settings in production: %v", err)
		}
		if cfg.AgentGateway.Broker.NATS.Account != account || cfg.AgentGateway.AgentJWTTTL != time.Hour {
			t.Fatalf("issuer settings = %q %s", cfg.AgentGateway.Broker.NATS.Account, cfg.AgentGateway.AgentJWTTTL)
		}
	})

	account, signingSeed := natsAccountKeys(t)
	user, err := nkeys.CreateUser()
	if err != nil {
		t.Fatal(err)
	}
	userSeed, _ := user.Seed()
	signing := write("signing", signingSeed, 0o600)
	for name, tc := range map[string]struct {
		override map[string]string
		ok       bool
	}{
		"issuer":                {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT": account, "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE": signing}, true},
		"account without key":   {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT": account}, false},
		"key without account":   {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE": signing}, false},
		"not an account key":    {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT": "UABC", "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE": signing}, false},
		"user seed as signer":   {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT": account, "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE": write("user-seed", string(userSeed), 0o600)}, false},
		"world-readable signer": {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT": account, "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE": write("open-signing", signingSeed, 0o644)}, false},
		"jwt ttl too short":     {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT": account, "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE": signing, "MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL": "1m"}, false},
		"jwt ttl too long":      {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT": account, "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE": signing, "MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL": "48h"}, false},
		"jwt ttl custom":        {map[string]string{"MACHINARCHY_BROKER_NATS_ACCOUNT": account, "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE": signing, "MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL": "10m"}, true},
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
			if tc.ok && (cfg.AgentGateway.Broker.NATS.Account != account || len(cfg.AgentGateway.Broker.NATS.AccountSigningKey) == 0) {
				t.Fatalf("issuer settings missing: %+v", cfg.AgentGateway)
			}
		})
	}
}

// natsAccountKeys returns an account public key and the seed of a second
// account key used as its signing key.
func natsAccountKeys(t *testing.T) (string, string) {
	t.Helper()
	account, err := nkeys.CreateAccount()
	if err != nil {
		t.Fatal(err)
	}
	public, _ := account.PublicKey()
	signer, err := nkeys.CreateAccount()
	if err != nil {
		t.Fatal(err)
	}
	seed, _ := signer.Seed()
	return public, string(seed)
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
		"MACHINARCHY_BROKER_ENGINE":                       "nats",
		"MACHINARCHY_BROKER_NATS_URL":                     "nats://127.0.0.1:4222",
		"MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE": token,
	}
	for name, tc := range map[string]struct {
		env  map[string]string
		ok   bool
		addr string
	}{
		"off by default":    {nil, true, ""},
		"plain in dev":      {map[string]string{"MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR": ":8443"}, true, ":8443"},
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
			if key == "MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR" {
				return ":8443"
			}
			return ""
		}
		readAgentGRPC(&cfg, get)
		return cfg.validateGRPC(Production)
	}()
	if err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("production plaintext gRPC = %v, want a TLS error", err)
	}
}
