package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// BrokerEngine selects the controller-internal message broker behind the
// agent gateway (ADR-059), like DatabaseEngine selects the store.
type BrokerEngine string

// BrokerConfig is MACHINARCHY_BROKER_*. An empty Engine means no broker and
// therefore no agent gateway.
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
	// Account and AccountSigningKey enable per-agent NATS user JWTs (operator
	// mode, AUDIT M-10). Required in production.
	Account           string
	AccountSigningKey []byte // nkey seed (SA...)
}

// RabbitMQConfig is MACHINARCHY_BROKER_RABBITMQ_*.
type RabbitMQConfig struct {
	URL    string
	CAFile string
}

// removedGatewayNATSKeys are the pre-broker names of the NATS settings. They
// are refused rather than silently ignored, so an upgrade cannot leave the
// gateway running without the credentials the operator thinks it has.
//
// #nosec G101 -- these are environment variable names, not credentials.
var removedGatewayNATSKeys = map[string]string{
	"MACHINARCHY_AGENT_GATEWAY_NATS_URL":                      "MACHINARCHY_BROKER_NATS_URL",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CREDENTIALS_FILE":         "MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CA_FILE":                  "MACHINARCHY_BROKER_NATS_CA_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_CERT_FILE":                "MACHINARCHY_BROKER_NATS_CERT_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_KEY_FILE":                 "MACHINARCHY_BROKER_NATS_KEY_FILE",
	"MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT":                  "MACHINARCHY_BROKER_NATS_ACCOUNT",
	"MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT_SIGNING_KEY_FILE": "MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE",
}

// loadBroker reads MACHINARCHY_BROKER_*. Production requires TLS to the broker
// and refuses the in-process memory engine.
func loadBroker(get func(string, ...string) string, environment Environment) (BrokerConfig, error) {
	for old, replacement := range removedGatewayNATSKeys {
		if get(old) != "" {
			return BrokerConfig{}, fmt.Errorf("%s was renamed to %s; set MACHINARCHY_BROKER_ENGINE=nats and use the new names", old, replacement)
		}
	}
	cfg := BrokerConfig{Engine: BrokerEngine(strings.ToLower(strings.TrimSpace(get("MACHINARCHY_BROKER_ENGINE"))))}
	switch cfg.Engine {
	case "":
		return cfg, nil
	case BrokerMemory:
		if environment == Production {
			return cfg, errors.New("MACHINARCHY_BROKER_ENGINE=memory is for development and tests only: commands are lost on restart and not shared between controllers")
		}
		return cfg, nil
	case BrokerNATS:
		return cfg, loadNATS(&cfg.NATS, get, environment)
	case BrokerRabbitMQ:
		return cfg, loadRabbitMQ(&cfg.RabbitMQ, get, environment)
	default:
		return cfg, fmt.Errorf("MACHINARCHY_BROKER_ENGINE must be 'nats', 'memory' or 'rabbitmq' (got: %q)", cfg.Engine)
	}
}

func loadRabbitMQ(cfg *RabbitMQConfig, get func(string, ...string) string, environment Environment) error {
	cfg.URL = strings.TrimSpace(get("MACHINARCHY_BROKER_RABBITMQ_URL"))
	parsed, err := url.Parse(cfg.URL)
	if err != nil || (parsed.Scheme != "amqp" && parsed.Scheme != "amqps") || parsed.Host == "" {
		return errors.New("MACHINARCHY_BROKER_RABBITMQ_URL must be an amqp:// or amqps:// URL")
	}
	if parsed.User != nil {
		return errors.New("MACHINARCHY_BROKER_RABBITMQ_URL must not embed credentials")
	}
	cfg.CAFile = strings.TrimSpace(get("MACHINARCHY_BROKER_RABBITMQ_CA_FILE"))
	if environment == Production && parsed.Scheme != "amqps" {
		return errors.New("production requires TLS to RabbitMQ: use an amqps:// URL")
	}
	return nil
}

func loadNATS(cfg *NATSConfig, get func(string, ...string) string, environment Environment) error {
	cfg.URL = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_URL"))
	parsed, err := url.Parse(cfg.URL)
	if err != nil || (parsed.Scheme != "nats" && parsed.Scheme != "tls") || parsed.Host == "" {
		return errors.New("MACHINARCHY_BROKER_NATS_URL must be a nats:// or tls:// URL")
	}
	if parsed.User != nil {
		return errors.New("MACHINARCHY_BROKER_NATS_URL must not embed credentials; use MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE")
	}
	cfg.CredentialsFile = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE"))
	cfg.CAFile = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CA_FILE"))
	cfg.CertFile = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_CERT_FILE"))
	cfg.KeyFile = strings.TrimSpace(get("MACHINARCHY_BROKER_NATS_KEY_FILE"))
	if (cfg.CertFile == "") != (cfg.KeyFile == "") {
		return errors.New("MACHINARCHY_BROKER_NATS_CERT_FILE and _KEY_FILE must be set together")
	}
	if environment == Production && parsed.Scheme != "tls" && cfg.CAFile == "" {
		return errors.New("production requires TLS to NATS: use a tls:// URL or set MACHINARCHY_BROKER_NATS_CA_FILE")
	}
	return nil
}

// Broker engines.
const (
	BrokerNATS     BrokerEngine = "nats"
	BrokerMemory   BrokerEngine = "memory"
	BrokerRabbitMQ BrokerEngine = "rabbitmq"
)
