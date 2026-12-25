package bootstrap

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/agentkeys"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/transport/http/v1/agents"
)

// newAgentGateway builds the gateway when it is configured, or returns nil.
func newAgentGateway(ctx context.Context, cfg bootconfig.AgentGatewayConfig, stores *store.Stores, secretStore agentkeys.SecretStore,
	commandSecrets agentgateway.CommandSecrets, registry prometheus.Registerer, listen func(context.Context, func(string))) (*agentgateway.Gateway, *agentkeys.Manager, error) {
	if !cfg.Enabled() {
		return nil, nil, nil
	}
	// The signing key lives in the Secret Store (Phase 16). The key file, if
	// still configured, is imported once so enrolled agents keep working.
	keys, err := agentkeys.New(stores.Agents, secretStore, componentLogger("agent-keys"))
	if err != nil {
		return nil, nil, err
	}
	if err := keys.Ensure(ctx, importSeed(cfg)); err != nil {
		return nil, nil, fmt.Errorf("agent gateway signing key: %w", err)
	}
	publicKeys := keys.PublicKeys()
	engine, err := newDelivery(cfg, stores.Operations, registry, listen)
	if err != nil {
		return nil, nil, fmt.Errorf("configure agent command delivery: %w", err)
	}
	if counting, ok := engine.(interface{ RegisterMetrics(prometheus.Registerer) }); ok {
		counting.RegisterMetrics(registry)
	}
	gateway, err := agentgateway.New(stores.Agents, agentgateway.Config{
		Delivery: engine, Commands: stores.Operations, Secrets: commandSecrets, Signer: keys.Signer(), EnrollmentToken: cfg.EnrollmentToken,
		LeaseTTL: cfg.LeaseTTL, Heartbeat: cfg.Heartbeat, Logger: slog.Default(), Registerer: registry,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("configure agent gateway: %w", err)
	}
	attrs := []any{"controller_public_key", publicKeys[0], "delivery", engine.Name()}
	if len(publicKeys) > 1 {
		attrs = append(attrs, "next_controller_public_key", publicKeys[1])
	}
	slog.Info("agent gateway configured", attrs...)
	return gateway, keys, nil
}

// agentKeyAPI adapts the manager for the HTTP API. Processes without a
// gateway pass a public-only manager; the endpoints answer 503 until a
// gateway has created a key.
func agentKeyAPI(keys *agentkeys.Manager) agents.SigningKeys {
	if keys == nil {
		return nil
	}
	return keys
}

// importSeed is the configured signing-key file's seed, or nil.
func importSeed(cfg bootconfig.AgentGatewayConfig) []byte {
	if len(cfg.SigningKeySeed) == ed25519.SeedSize {
		return cfg.SigningKeySeed
	}
	return nil
}
