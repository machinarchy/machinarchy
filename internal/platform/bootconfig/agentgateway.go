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
	// PublicURL is MACHINARCHY_PUBLIC_URL as it was given, read also without
	// mail: the web address a machine gets the agent from (ADR-135 §3).
	PublicURL string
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

// loadAgentGateway reads MACHINARCHY_AGENT_GATEWAY_* and the broker, and
// checks them. All key material comes from 0600 files.
func (c *Config) loadAgentGateway(get getter) error {
	var wrong Mistakes
	var gateway AgentGatewayConfig
	var err error
	gateway.Broker, err = loadBroker(get, c.Environment)
	wrong.add(err)
	enabled := strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_ENABLED", "false"))
	if gateway.On, err = strconv.ParseBool(enabled); err != nil {
		wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_ENABLED must be true or false"))
		return wrong.err()
	}
	if !gateway.Enabled() {
		if gateway.Broker.Engine != "" {
			wrong.add(errors.New("MACHINARCHY_BROKER_ENGINE is set but the agent gateway is off: set MACHINARCHY_AGENT_GATEWAY_ENABLED=true"))
		}
		return wrong.err()
	}
	wrong.add(loadAgentSigner(&gateway, get))
	// Hosts enrol with owner-issued, single-use tokens (POST
	// /api/v1/agents/enrollment-tokens). A shared token accepted from any host
	// remains for local development only (AUDIT M-4).
	if tokenFile := strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE")); tokenFile != "" {
		token, err := readSecretFile(tokenFile, "MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE")
		wrong.add(err)
		gateway.EnrollmentToken = strings.TrimSpace(string(token))
	}
	wrong.add(readAgentTiming(&gateway, get))
	gateway.URL = strings.TrimSuffix(strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_URL")), "/")
	wrong.add(readAgentGRPC(&gateway, get))

	gateway = gateway.WithDefaults().WithClientCertDefault(c.Environment)
	wrong.add(gateway.validateOwn(c.Environment))
	// The public URL names the address for agents also where no mail is set up.
	gateway.PublicURL = strings.TrimSpace(get("MACHINARCHY_PUBLIC_URL"))
	c.AgentGateway = gateway.WithURLFrom(gateway.PublicURL)
	return wrong.err()
}

// readAgentTiming reads the lease and the heartbeat. When one is wrong both
// are left to the defaults, so that they are not compared.
func readAgentTiming(cfg *AgentGatewayConfig, get getter) error {
	var wrong Mistakes
	lease, err := parseDurationBounds(get("MACHINARCHY_AGENT_GATEWAY_LEASE_TTL", DefaultAgentLeaseTTL.String()), "MACHINARCHY_AGENT_GATEWAY_LEASE_TTL", false)
	wrong.add(err)
	heartbeat, err := parseDurationBounds(get("MACHINARCHY_AGENT_GATEWAY_HEARTBEAT", DefaultAgentHeartbeat.String()), "MACHINARCHY_AGENT_GATEWAY_HEARTBEAT", false)
	wrong.add(err)
	if len(wrong) == 0 {
		cfg.LeaseTTL, cfg.Heartbeat = lease, heartbeat
	}
	return wrong.err()
}

// Validate checks the broker and, when the gateway is enabled, its
// enrollment, timing and gRPC rules. Production refuses a shared enrollment
// token and requires TLS on the gRPC listener.
func (c AgentGatewayConfig) Validate(environment Environment) error {
	var wrong Mistakes
	wrong.add(c.Broker.Validate(environment))
	if c.Enabled() {
		wrong.add(c.validateOwn(environment))
	}
	return wrong.err()
}

// validateOwn checks an enabled gateway without its broker.
func (c AgentGatewayConfig) validateOwn(environment Environment) error {
	var wrong Mistakes
	if c.EnrollmentToken != "" {
		if n := len(c.EnrollmentToken); environment == Production {
			wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE (a shared token) is for development only; issue per-host tokens with POST /api/v1/agents/enrollment-tokens"))
		} else if n < minAgentEnrollmentLength || n > maxAgentEnrollmentLength || strings.ContainsAny(c.EnrollmentToken, " \t\r\n") {
			wrong.add(errors.New("the token in the file named by MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE must be 32 to 256 characters without whitespace"))
		}
	}
	if c.Heartbeat < minAgentHeartbeat || c.Heartbeat*2 > c.LeaseTTL {
		wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_HEARTBEAT must be at least 5s and at most half of MACHINARCHY_AGENT_GATEWAY_LEASE_TTL"))
	}
	if c.URL != "" {
		if !agentURLShape.MatchString(c.URL) {
			wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_URL must be https://HOST[:PORT] (http only in development)"))
		} else if environment == Production && strings.HasPrefix(c.URL, "http://") {
			wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_URL must use https in production"))
		}
	}
	wrong.add(c.validateGRPC(environment))
	return wrong.err()
}

// readAgentGRPC reads the agent-facing gRPC listener settings (ADR-059).
func readAgentGRPC(cfg *AgentGatewayConfig, get getter) error {
	var wrong Mistakes
	cfg.GRPCAddr = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR"))
	cfg.GRPCCertFile = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE"))
	cfg.GRPCKeyFile = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE"))
	cfg.GRPCClientCert = strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT"))
	if raw := strings.TrimSpace(get("MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT")); raw != "" {
		plaintext, err := strconv.ParseBool(raw)
		if err != nil {
			wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT must be true or false"))
		}
		cfg.GRPCPlaintext = plaintext
	}
	for _, setting := range []struct {
		name string
		into *int
	}{
		{"MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS", &cfg.GRPCMaxConnections},
		{"MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS_PER_ADDRESS", &cfg.GRPCMaxConnectionsPerAddress},
	} {
		if raw := strings.TrimSpace(get(setting.name)); raw != "" {
			n, err := parseAtLeast(raw, setting.name, 1)
			wrong.add(err)
			*setting.into = n
		}
	}
	return wrong.err()
}

// validateGRPC checks the gRPC listener settings. TLS is never optional in
// production, and a half-configured pair or files without TLS are refused.
func (c AgentGatewayConfig) validateGRPC(environment Environment) error {
	var wrong Mistakes
	if (c.GRPCCertFile == "") != (c.GRPCKeyFile == "") {
		wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE and MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE must be set together"))
	}
	switch c.GRPCClientCert {
	case "", ClientCertOptional, ClientCertRequired:
	default:
		wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT must be optional or required"))
	}
	if c.GRPCPlaintext {
		wrong.add(c.validatePlaintext(environment))
	} else if c.GRPCAddr == "" && c.GRPCCertFile != "" {
		wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE needs MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR"))
	}
	if c.GRPCAddr != "" {
		if _, _, err := net.SplitHostPort(c.GRPCAddr); err != nil {
			wrong.add(errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR must be host:port"))
		}
	}
	return wrong.err()
}

// validatePlaintext says the first thing that speaks against an agent port
// without TLS: turning that off settles them all.
func (c AgentGatewayConfig) validatePlaintext(environment Environment) error {
	switch {
	case environment == Production && c.GRPCAddr != "":
		return errors.New("production requires TLS on the agent gRPC listener: remove MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT")
	case c.GRPCClientCert == ClientCertRequired:
		return errors.New("MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required needs TLS on the agent port: remove MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT")
	case c.GRPCCertFile != "":
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT and the certificate files contradict each other: remove one")
	case c.GRPCAddr == "":
		return errors.New("MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT needs MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR")
	}
	return nil
}

// loadAgentSigner reads the optional signing-key file. The controller
// signing key lives in the Secret Store (Phase 16); the file is imported
// once, at the first start after the upgrade, so enrolled agents keep
// working. Without it a key is generated.
func loadAgentSigner(cfg *AgentGatewayConfig, get getter) error {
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
