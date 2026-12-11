package bootconfig

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// BrokerEngine selects the message broker of the broker delivery engine
// (ADR-082). Empty selects delivery from the database.
type BrokerEngine string

// BrokerConfig is MACHINARCHY_BROKER_*.
type BrokerConfig struct {
	Engine   BrokerEngine
	NATS     NATSConfig
	RabbitMQ RabbitMQConfig
}

// NATSConfig is MACHINARCHY_BROKER_NATS_*.
type NATSConfig struct {
	URL             string
	CredentialsFile string
	CAFile          string
	CertFile        string
	KeyFile         string
}

// RabbitMQConfig is MACHINARCHY_BROKER_RABBITMQ_*.
type RabbitMQConfig struct {
	URL    string
	CAFile string
}

// removedBrokerKeys configured the per-agent NATS credential, which no agent
// gets any more (ADR-082). They are refused so an operator learns that.
//
// #nosec G101 -- these are environment variable names, not credentials.
var removedBrokerKeys = []string{
	"MACHINARCHY_BROKER_NATS_ACCOUNT",
	"MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE",
	"MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL",
	"MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT",
	"MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT_SIGNING_KEY_FILE",
}

// removedGatewayNATSKeys are the pre-broker names of the NATS settings. They
// are refused rather than silently ignored, so an upgrade cannot leave the
// gateway running without the credentials the operator thinks it has.
//
// #nosec G101 -- these are environment variable names, not credentials.
var removedGatewayNATSKeys = map[string]string{
	"MACHINARCHY_AGENT_GATEWAY_NATS_URL":              "MACHINARCHY_BROKER_NATS_URL",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CREDENTIALS_FILE": "MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CA_FILE":          "MACHINARCHY_BROKER_NATS_CA_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CERT_FILE":        "MACHINARCHY_BROKER_NATS_CERT_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_KEY_FILE":         "MACHINARCHY_BROKER_NATS_KEY_FILE",
}

// loadBroker reads MACHINARCHY_BROKER_*. It refuses the removed gateway
// names; Validate checks the values.
func loadBroker(get func(string, ...string) string) (BrokerConfig, error) {
	for _, key := range removedBrokerKeys {
		if get(key) != "" {
			return BrokerConfig{}, fmt.Errorf("%s was removed: agents get no broker credential; unset it", key)
		}
	}
	for old, replacement := range removedGatewayNATSKeys {
		if get(old) != "" {
			return BrokerConfig{}, fmt.Errorf("%s was renamed to %s; set MACHINARCHY_BROKER_ENGINE=nats and use the new names", old, replacement)
		}
	}
	cfg := BrokerConfig{Engine: BrokerEngine(strings.ToLower(strings.TrimSpace(get("MACHINARCHY_BROKER_ENGINE"))))}
	switch cfg.Engine {
	case BrokerNATS:
		cfg.NATS = loadNATS(get)
	case BrokerRabbitMQ:
		cfg.RabbitMQ = loadRabbitMQ(get)
	}
	return cfg, nil
}

// Validate checks the selected engine's settings. Production requires TLS to
// the broker.
func (c BrokerConfig) Validate(environment Environment) error {
	switch c.Engine {
	case "":
		return nil
	case BrokerNATS:
		return c.NATS.Validate(environment)
	case BrokerRabbitMQ:
		return c.RabbitMQ.Validate(environment)
	default:
		return fmt.Errorf("MACHINARCHY_BROKER_ENGINE must be empty (deliver from the database), 'nats' or 'rabbitmq' (got: %q)", c.Engine)
	}
}

func loadRabbitMQ(get func(string, ...string) string) RabbitMQConfig {
	return RabbitMQConfig{
		URL:    strings.TrimSpace(get("MACHINARCHY_BROKER_RABBITMQ_URL")),
		CAFile: strings.TrimSpace(get("MACHINARCHY_BROKER_RABBITMQ_CA_FILE")),
	}
}

// Validate checks the URL and, in production, that it uses TLS.
func (c RabbitMQConfig) Validate(environment Environment) error {
	parsed, err := url.Parse(c.URL)
	if err != nil || (parsed.Scheme != "amqp" && parsed.Scheme != "amqps") || parsed.Host == "" {
		return errors.New("MACHINARCHY_BROKER_RABBITMQ_URL must be an amqp:// or amqps:// URL")
	}
	if parsed.User != nil {
		return errors.New("MACHINARCHY_BROKER_RABBITMQ_URL must not embed credentials")
	}
	if environment == Production && parsed.Scheme != "amqps" {
		return errors.New("production requires TLS to RabbitMQ: use an amqps:// URL")
	}
	return nil
}

func loadNATS(get func(string, ...string) string) NATSConfig {
	return NATSConfig{
		URL:             strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_URL")),
		CredentialsFile: strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE")),
		CAFile:          strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CA_FILE")),
		CertFile:        strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CERT_FILE")),
		KeyFile:         strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_KEY_FILE")),
	}
}

// Validate checks the URL, the client certificate pair and, in production,
// that the connection uses TLS and the controller's own credential.
func (c NATSConfig) Validate(environment Environment) error {
	parsed, err := url.Parse(c.URL)
	if err != nil || (parsed.Scheme != "nats" && parsed.Scheme != "tls") || parsed.Host == "" {
		return errors.New("MACHINARCHY_BROKER_NATS_URL must be a nats:// or tls:// URL")
	}
	if parsed.User != nil {
		return errors.New("MACHINARCHY_BROKER_NATS_URL must not embed credentials; use MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE")
	}
	if (c.CertFile == "") != (c.KeyFile == "") {
		return errors.New("MACHINARCHY_BROKER_NATS_CERT_FILE and _KEY_FILE must be set together")
	}
	if environment == Production && parsed.Scheme != "tls" && c.CAFile == "" {
		return errors.New("production requires TLS to NATS: use a tls:// URL or set MACHINARCHY_BROKER_NATS_CA_FILE")
	}
	if environment == Production && c.CredentialsFile == "" && c.CertFile == "" {
		return errors.New("production requires the controller's own NATS credential: set MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE or _CERT_FILE and _KEY_FILE")
	}
	return nil
}

// Broker engines.
const (
	BrokerNATS     BrokerEngine = "nats"
	BrokerRabbitMQ BrokerEngine = "rabbitmq"
)
