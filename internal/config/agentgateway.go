package config

import (
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/nats-io/nkeys"
)

// AgentGatewayConfig enables the controller side of the agent protocol. The
// gateway is off unless a broker engine is set.
type AgentGatewayConfig struct {
	Broker BrokerConfig
	// SigningKeySeed is imported into the Secret Store once, then unused
	// (MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE, optional).
	SigningKeySeed  []byte
	EnrollmentToken string
	LeaseTTL        time.Duration
	Heartbeat       time.Duration
	// AgentJWTTTL is the per-agent broker credential lifetime (NATS only).
	AgentJWTTTL time.Duration
	// GRPCAddr is the listen address of the agent-facing gRPC service
	// (MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR, ADR-059). Empty: not served.
	// GRPCCertFile and GRPCKeyFile terminate TLS on it; production requires
	// them.
	GRPCAddr     string
	GRPCCertFile string
	GRPCKeyFile  string
	// GRPCClientCert says whether agents must present their client
	// certificate (MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT, ADR-069):
	// ClientCertOptional (default, also "") or ClientCertRequired.
	GRPCClientCert string
}

// Values of MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT.
const (
	ClientCertOptional = "optional"
	ClientCertRequired = "required"
)

// Enabled reports whether the gateway is configured.
func (c AgentGatewayConfig) Enabled() bool { return c.Broker.Engine != "" }

// Agent gateway defaults.
const (
	DefaultAgentLeaseTTL     = 60 * time.Second
	DefaultAgentHeartbeat    = 15 * time.Second
	DefaultAgentJWTTTL       = time.Hour
	minAgentHeartbeat        = 5 * time.Second
	minAgentJWTTTL           = 5 * time.Minute
	maxAgentJWTTTL           = 24 * time.Hour
	minAgentEnrollmentLength = 32
	maxAgentEnrollmentLength = 256
)

// WithDefaults fills the unset lease and heartbeat of an enabled gateway.
// AgentJWTTTL stays unset: it applies only when per-agent NATS credentials
// are configured.
func (c AgentGatewayConfig) WithDefaults() AgentGatewayConfig {
	c.Broker = c.Broker.WithDefaults()
	if !c.Enabled() {
		return c
	}
	if c.LeaseTTL == 0 {
		c.LeaseTTL = DefaultAgentLeaseTTL
	}
	if c.Heartbeat == 0 {
		c.Heartbeat = DefaultAgentHeartbeat
	}
	return c
}

// loadAgentGateway reads MACHINARCHY_AGENT_GATEWAY_* and the broker. All key
// material comes from 0600 files. Validate checks the result.
func loadAgentGateway(get func(string, ...string) string) (AgentGatewayConfig, error) {
	var cfg AgentGatewayConfig
	var err error
	if cfg.Broker, err = loadBroker(get); err != nil {
		return cfg, err
	}
	if !cfg.Enabled() {
		return cfg, nil
	}
	if err := loadAgentSigner(&cfg, get); err != nil {
		return cfg, err
	}
	// Hosts enrol with owner-issued, single-use tokens (POST
	// /api/v1/agents/enrollment-tokens). A shared token accepted from any host
	// remains for local development only (AUDIT M-4).
	if tokenFile := strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE")); tokenFile != "" {
		token, err := readSecretFile(tokenFile, "MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE")
		if err != nil {
			return cfg, err
		}
		cfg.EnrollmentToken = strings.TrimSpace(string(token))
	}
	if cfg.LeaseTTL, err = parseDurationBounds(get("MACHINARCHY_AGENT_GATEWAY_LEASE_TTL", DefaultAgentLeaseTTL.String()), "MACHINARCHY_AGENT_GATEWAY_LEASE_TTL", false); err != nil {
		return cfg, err
	}
	if cfg.Heartbeat, err = parseDurationBounds(get("MACHINARCHY_AGENT_GATEWAY_HEARTBEAT", DefaultAgentHeartbeat.String()), "MACHINARCHY_AGENT_GATEWAY_HEARTBEAT", false); err != nil {
		return cfg, err
	}
	if cfg.Broker.Engine == BrokerNATS {
		if err := loadAgentNATSIssuer(&cfg, get); err != nil {
			return cfg, err
		}
	}
	readAgentGRPC(&cfg, get)
	return cfg, nil
}

// Validate checks the broker and, when the gateway is enabled, its
// enrollment, timing, per-agent credential and gRPC rules. Production
// refuses a shared enrollment token and requires per-agent NATS credentials
// and TLS on the gRPC listener.
func (c AgentGatewayConfig) Validate(environment Environment) error {
	if err := c.Broker.Validate(environment); err != nil {
		return err
	}
	if !c.Enabled() {
		return nil
	}
	if c.EnrollmentToken != "" {
		if environment == Production {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE (a shared token) is for development only; issue per-host tokens with POST /api/v1/agents/enrollment-tokens")
		}
		if n := len(c.EnrollmentToken); n < minAgentEnrollmentLength || n > maxAgentEnrollmentLength || strings.ContainsAny(c.EnrollmentToken, " \t\r\n") {
			return errors.New("the agent enrollment token must be 32 to 256 characters without whitespace")
		}
	}
	if c.Heartbeat < minAgentHeartbeat || c.Heartbeat*2 > c.LeaseTTL {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_HEARTBEAT must be at least 5s and at most half the lease TTL")
	}
	if c.Broker.Engine == BrokerNATS {
		if len(c.Broker.NATS.AccountSigningKey) == 0 {
			if environment == Production {
				return errors.New("production requires per-agent NATS credentials: set MACHINARCHY_BROKER_NATS_ACCOUNT and MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE (see docs/operations.md#agent-gateway)")
			}
		} else if c.AgentJWTTTL < minAgentJWTTTL || c.AgentJWTTTL > maxAgentJWTTTL || c.AgentJWTTTL < 2*c.Heartbeat {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL must be between 5m and 24h and at least twice the heartbeat")
		}
	}
	return c.validateGRPC(environment)
}

// readAgentGRPC reads the agent-facing gRPC listener settings (ADR-059).
func readAgentGRPC(cfg *AgentGatewayConfig, get func(string, ...string) string) {
	cfg.GRPCAddr = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR"))
	cfg.GRPCCertFile = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE"))
	cfg.GRPCKeyFile = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE"))
	cfg.GRPCClientCert = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT", ClientCertOptional))
}

// validateGRPC checks the gRPC listener settings. TLS is never optional in
// production and a half-configured pair is refused.
func (c AgentGatewayConfig) validateGRPC(environment Environment) error {
	if (c.GRPCCertFile == "") != (c.GRPCKeyFile == "") {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE and _KEY_FILE must be set together")
	}
	switch c.GRPCClientCert {
	case "", ClientCertOptional:
	case ClientCertRequired:
		if c.GRPCCertFile == "" {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required needs MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE and _KEY_FILE")
		}
	default:
		return errors.New("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT must be optional or required")
	}
	if c.GRPCAddr == "" {
		if c.GRPCCertFile != "" {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE needs MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR")
		}
		return nil
	}
	if _, _, err := net.SplitHostPort(c.GRPCAddr); err != nil {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR must be host:port")
	}
	if environment == Production && c.GRPCCertFile == "" {
		return errors.New("production requires TLS on the agent gRPC listener: set MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE and _KEY_FILE")
	}
	return nil
}

// loadAgentSigner reads the optional signing-key file. The controller
// signing key lives in the Secret Store (Phase 16); the file is imported
// once, at the first start after the upgrade, so enrolled agents keep
// working. Without it a key is generated.
func loadAgentSigner(cfg *AgentGatewayConfig, get func(string, ...string) string) error {
	keyFile := strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE"))
	if keyFile == "" {
		return nil
	}
	raw, err := readSecretFile(keyFile, "MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE")
	if err != nil {
		return err
	}
	if cfg.SigningKeySeed, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw))); err != nil || len(cfg.SigningKeySeed) != 32 {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE must hold a base64-encoded 32-byte Ed25519 seed (openssl rand -base64 32)")
	}
	return nil
}

// loadAgentNATSIssuer reads the NATS account settings that let the gateway
// issue each agent its own NATS user JWT. Without them every agent shares the
// bootstrap credential's permissions, so Validate requires them in production.
func loadAgentNATSIssuer(cfg *AgentGatewayConfig, get func(string, ...string) string) error {
	cfg.Broker.NATS.Account = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_ACCOUNT"))
	keyFile := strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE"))
	if cfg.Broker.NATS.Account == "" && keyFile == "" {
		return nil
	}
	if cfg.Broker.NATS.Account == "" || keyFile == "" {
		return errors.New("MACHINARCHY_BROKER_NATS_ACCOUNT and _NATS_ACCOUNT_SIGNING_KEY_FILE must be set together")
	}
	if !nkeys.IsValidPublicAccountKey(cfg.Broker.NATS.Account) {
		return errors.New("MACHINARCHY_BROKER_NATS_ACCOUNT must be a NATS account public key (starting with A)")
	}
	seed, err := readSecretFile(keyFile, "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE")
	if err != nil {
		return err
	}
	seed = []byte(strings.TrimSpace(string(seed)))
	signer, err := nkeys.FromSeed(seed)
	if err != nil {
		return errors.New("MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE must hold an account nkey seed (starting with SA)")
	}
	if public, err := signer.PublicKey(); err != nil || !nkeys.IsValidPublicAccountKey(public) {
		return errors.New("MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE must hold an account nkey seed (starting with SA)")
	}
	signer.Wipe()
	cfg.Broker.NATS.AccountSigningKey = seed
	if cfg.AgentJWTTTL, err = parseDurationBounds(get("MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL", DefaultAgentJWTTTL.String()), "MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL", false); err != nil {
		return err
	}
	return nil
}
