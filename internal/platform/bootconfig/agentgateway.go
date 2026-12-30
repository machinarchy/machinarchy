package bootconfig

import (
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AgentGatewayConfig enables the controller side of the agent protocol. The
// gateway is off unless MACHINARCHY_AGENT_GATEWAY_ENABLED is true.
type AgentGatewayConfig struct {
	// On turns the gateway on; use Enabled.
	On bool
	// Broker selects the broker delivery engine; without one commands are
	// delivered from the database (ADR-082).
	Broker BrokerConfig
	// SigningKeySeed is imported into the Secret Store once, then unused
	// (MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE, optional).
	SigningKeySeed  []byte
	EnrollmentToken string
	LeaseTTL        time.Duration
	Heartbeat       time.Duration
	// GRPCAddr is the listen address of the agent-facing gRPC service
	// (MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR, ADR-059). Empty: not served.
	// The port always has TLS with a certificate the server makes itself
	// (ADR-135 §1). GRPCCertFile and GRPCKeyFile add one for agents and
	// proxies that do not accept that one. GRPCPlaintext turns TLS off
	// (MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT), in development only.
	GRPCAddr      string
	GRPCCertFile  string
	GRPCKeyFile   string
	GRPCPlaintext bool
	// URL is the address agents are told to connect to (ADR-135 §2): the
	// setting MACHINARCHY_AGENT_GATEWAY_URL, else derived by WithURLFrom.
	// Empty: clients use the address they reach the server at.
	URL string
	// GRPCClientCert says whether agents must present their client
	// certificate (MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT, ADR-069):
	// ClientCertOptional or ClientCertRequired. Unset (""), it is resolved by
	// WithClientCertDefault: required in production when the listener is
	// served (ADR-100), otherwise optional.
	GRPCClientCert string
	// GRPCMaxConnections and GRPCMaxConnectionsPerAddress bound the
	// connections of the gRPC listener (MACHINARCHY_AGENT_GATEWAY_GRPC_
	// MAX_CONNECTIONS and _PER_ADDRESS). Zero uses the service's default.
	GRPCMaxConnections           int
	GRPCMaxConnectionsPerAddress int
}

// Values of MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT.
const (
	ClientCertOptional = "optional"
	ClientCertRequired = "required"
)

// WithClientCertDefault resolves an unset GRPCClientCert: ClientCertRequired
// in production when the gRPC listener is served, ClientCertOptional
// otherwise. An explicit value is kept (ADR-100, D16).
func (c AgentGatewayConfig) WithClientCertDefault(environment Environment) AgentGatewayConfig {
	if !c.Enabled() || c.GRPCClientCert != "" {
		return c
	}
	c.GRPCClientCert = ClientCertOptional
	if environment == Production && c.GRPCAddr != "" {
		c.GRPCClientCert = ClientCertRequired
	}
	return c
}

// WithURLFrom fills an unset URL with the name in publicURL and the port for
// agents. A public URL that names no host, or no served port, leaves it unset.
func (c AgentGatewayConfig) WithURLFrom(publicURL string) AgentGatewayConfig {
	if !c.Enabled() || c.URL != "" {
		return c
	}
	public, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil || (public.Scheme != "https" && public.Scheme != "http") || public.Hostname() == "" {
		return c
	}
	_, port, err := net.SplitHostPort(c.GRPCAddr)
	if err != nil || port == "" || port == "0" {
		return c
	}
	scheme := "https"
	if c.GRPCPlaintext {
		scheme = "http"
	}
	if derived := scheme + "://" + net.JoinHostPort(public.Hostname(), port); agentURLShape.MatchString(derived) {
		c.URL = derived
	}
	return c
}

// agentURLShape is what the agent and its installer accept.
var agentURLShape = regexp.MustCompile(`^https?://(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]+)(:[0-9]{1,5})?$`)

// Enabled reports whether the gateway is on.
func (c AgentGatewayConfig) Enabled() bool { return c.On }

// Agent gateway defaults.
const (
	DefaultAgentLeaseTTL     = 60 * time.Second
	DefaultAgentHeartbeat    = 15 * time.Second
	minAgentHeartbeat        = 5 * time.Second
	minAgentEnrollmentLength = 32
	maxAgentEnrollmentLength = 256
)

// WithDefaults fills the unset lease and heartbeat of an enabled gateway.
func (c AgentGatewayConfig) WithDefaults() AgentGatewayConfig {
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
	if cfg.On, err = strconv.ParseBool(strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_ENABLED", "false"))); err != nil {
		return cfg, errors.New("MACHINARCHY_AGENT_GATEWAY_ENABLED must be true or false")
	}
	if !cfg.Enabled() {
		if cfg.Broker.Engine != "" {
			return cfg, errors.New("MACHINARCHY_BROKER_ENGINE is set but the agent gateway is off: set MACHINARCHY_AGENT_GATEWAY_ENABLED=true")
		}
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
	cfg.URL = strings.TrimSuffix(strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_URL")), "/")
	return cfg, readAgentGRPC(&cfg, get)
}

// Validate checks the broker and, when the gateway is enabled, its
// enrollment, timing and gRPC rules. Production refuses a shared enrollment
// token and requires TLS on the gRPC listener.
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
	if c.URL != "" {
		if !agentURLShape.MatchString(c.URL) {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_URL must be https://HOST[:PORT] (http only in development)")
		}
		if environment == Production && strings.HasPrefix(c.URL, "http://") {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_URL must use https in production")
		}
	}
	return c.validateGRPC(environment)
}

// readAgentGRPC reads the agent-facing gRPC listener settings (ADR-059).
func readAgentGRPC(cfg *AgentGatewayConfig, get func(string, ...string) string) error {
	cfg.GRPCAddr = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR"))
	cfg.GRPCCertFile = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE"))
	cfg.GRPCKeyFile = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE"))
	cfg.GRPCClientCert = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT"))
	if raw := strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT")); raw != "" {
		plaintext, err := strconv.ParseBool(raw)
		if err != nil {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT must be true or false")
		}
		cfg.GRPCPlaintext = plaintext
	}
	for key, field := range map[string]*int{
		"MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS":             &cfg.GRPCMaxConnections,
		"MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS_PER_ADDRESS": &cfg.GRPCMaxConnectionsPerAddress,
	} {
		raw := strings.TrimSpace(get(key))
		if raw == "" {
			continue
		}
		n, err := parseNumericBounds(raw, key, 1, false)
		if err != nil {
			return err
		}
		*field = n
	}
	return nil
}

// validateGRPC checks the gRPC listener settings. TLS is never optional in
// production, and a half-configured pair or files without TLS are refused.
func (c AgentGatewayConfig) validateGRPC(environment Environment) error {
	if (c.GRPCCertFile == "") != (c.GRPCKeyFile == "") {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE and _KEY_FILE must be set together")
	}
	switch c.GRPCClientCert {
	case "", ClientCertOptional:
	case ClientCertRequired:
		if c.GRPCPlaintext {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required needs TLS on the agent port: remove MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT")
		}
	default:
		return errors.New("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT must be optional or required")
	}
	if c.GRPCPlaintext && c.GRPCCertFile != "" {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT and the certificate files contradict each other: remove one")
	}
	if c.GRPCAddr == "" {
		if c.GRPCPlaintext {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT needs MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR")
		}
		if c.GRPCCertFile != "" {
			return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE needs MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR")
		}
		return nil
	}
	if _, _, err := net.SplitHostPort(c.GRPCAddr); err != nil {
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR must be host:port")
	}
	if environment == Production && c.GRPCPlaintext {
		return errors.New("production requires TLS on the agent gRPC listener: remove MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT")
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
