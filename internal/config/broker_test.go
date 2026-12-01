package config

import (
	"strings"
	"testing"
)

// TestLoadIgnoresLegacyBrokerSettings proves no process requires NATS any
// more (AUDIT A-04/R-05): a leftover or malformed MACHINARCHY_BROKER_URL must
// not block startup, and the removed --broker-url flag is rejected.
func TestLoadIgnoresLegacyBrokerSettings(t *testing.T) {
	setCommonEnv(t)
	t.Setenv("MACHINARCHY_BROKER_URL", "not-a-nats-url")
	if _, err := Load(); err != nil {
		t.Fatalf("Load() error = %v; the API must not depend on NATS", err)
	}
	if _, err := LoadCommandLine([]string{"--broker-url", "nats://x:4222"}); err == nil {
		t.Fatal("removed --broker-url flag was accepted")
	}
}

func TestLoadBrokerEngine(t *testing.T) {
	for name, tc := range map[string]struct {
		env     map[string]string
		prod    bool
		wantErr string // empty: must load
	}{
		"no engine, gateway off":     {nil, false, ""},
		"memory in development":      {map[string]string{"MACHINARCHY_BROKER_ENGINE": "memory"}, false, ""},
		"memory in production":       {map[string]string{"MACHINARCHY_BROKER_ENGINE": "memory"}, true, "development and tests only"},
		"unknown engine":             {map[string]string{"MACHINARCHY_BROKER_ENGINE": "kafka"}, false, "must be 'nats'"},
		"engine is case-insensitive": {map[string]string{"MACHINARCHY_BROKER_ENGINE": "MEMORY"}, false, ""},
		"nats without url":           {map[string]string{"MACHINARCHY_BROKER_ENGINE": "nats"}, false, "MACHINARCHY_BROKER_NATS_URL"},
		"rabbitmq":                   {map[string]string{"MACHINARCHY_BROKER_ENGINE": "rabbitmq", "MACHINARCHY_BROKER_RABBITMQ_URL": "amqp://mq:5672"}, false, ""},
		"rabbitmq without url":       {map[string]string{"MACHINARCHY_BROKER_ENGINE": "rabbitmq"}, false, "amqp:// or amqps://"},
		"rabbitmq bad scheme":        {map[string]string{"MACHINARCHY_BROKER_ENGINE": "rabbitmq", "MACHINARCHY_BROKER_RABBITMQ_URL": "http://mq"}, false, "amqp:// or amqps://"},
		"rabbitmq credentials":       {map[string]string{"MACHINARCHY_BROKER_ENGINE": "rabbitmq", "MACHINARCHY_BROKER_RABBITMQ_URL": "amqp://u:p@mq"}, false, "must not embed credentials"},
		"rabbitmq plain in prod":     {map[string]string{"MACHINARCHY_BROKER_ENGINE": "rabbitmq", "MACHINARCHY_BROKER_RABBITMQ_URL": "amqp://mq"}, true, "amqps://"},
		"old nats url refused": {map[string]string{"MACHINARCHY_BROKER_ENGINE": "nats", "MACHINARCHY_BROKER_NATS_URL": "nats://x:4222",
			"MACHINARCHY_AGENT_GATEWAY_NATS_URL": "nats://x:4222"}, false, "was renamed to MACHINARCHY_BROKER_NATS_URL"},
		"old name refused without engine": {map[string]string{"MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT": "A"}, false, "was renamed to MACHINARCHY_BROKER_NATS_ACCOUNT"},
	} {
		t.Run(name, func(t *testing.T) {
			setCommonEnv(t)
			if tc.prod {
				t.Setenv("MACHINARCHY_ENVIRONMENT", "production")
				t.Setenv("MACHINARCHY_ENCRYPTION_SECRET", "abcdef0123456789abcdef0123456789")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Load() = %v", err)
				}
				if want := tc.env["MACHINARCHY_BROKER_ENGINE"] != ""; cfg.AgentGateway.Enabled() != want {
					t.Fatalf("Enabled() = %v, want %v", cfg.AgentGateway.Enabled(), want)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Load() error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}
