package bootstrap

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"os"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"github.com/machinarchy/machinarchy/internal/broker"
	"github.com/machinarchy/machinarchy/internal/broker/memory"
	natsbroker "github.com/machinarchy/machinarchy/internal/broker/nats"
	"github.com/machinarchy/machinarchy/internal/broker/rabbitmq"
	"github.com/machinarchy/machinarchy/internal/config"
)

// newBroker builds the broker selected by MACHINARCHY_BROKER_ENGINE, the way
// the store opens the database engine named in its configuration.
func newBroker(cfg config.AgentGatewayConfig) (broker.Broker, error) {
	switch cfg.Broker.Engine {
	case config.BrokerNATS:
		return newNATSBroker(cfg)
	case config.BrokerRabbitMQ:
		return newRabbitMQBroker(cfg.Broker.RabbitMQ)
	case config.BrokerMemory:
		return memory.New(), nil
	default:
		return nil, fmt.Errorf("unknown broker engine %q", cfg.Broker.Engine)
	}
}

func newNATSBroker(cfg config.AgentGatewayConfig) (broker.Broker, error) {
	n := cfg.Broker.NATS
	var options []nats.Option
	if n.CredentialsFile != "" {
		options = append(options, nats.UserCredentials(n.CredentialsFile))
	}
	if n.CAFile != "" {
		options = append(options, nats.RootCAs(n.CAFile))
	}
	if n.CertFile != "" {
		options = append(options, nats.ClientCert(n.CertFile, n.KeyFile))
	}
	var issuer *natsbroker.Issuer
	if n.Account != "" {
		signer, err := nkeys.FromSeed(n.AccountSigningKey)
		if err != nil {
			return nil, fmt.Errorf("load the NATS account signing key: %w", err)
		}
		issuer = &natsbroker.Issuer{Account: n.Account, Signer: signer, TTL: cfg.AgentJWTTTL}
	}
	return natsbroker.New(natsbroker.Config{URL: n.URL, Options: options, Issuer: issuer, Logger: slog.Default()})
}

func newRabbitMQBroker(r config.RabbitMQConfig) (broker.Broker, error) {
	var tlsConfig *tls.Config
	if r.CAFile != "" {
		// #nosec G304 -- the path is operator configuration.
		pem, err := os.ReadFile(r.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read MACHINARCHY_BROKER_RABBITMQ_CA_FILE: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("MACHINARCHY_BROKER_RABBITMQ_CA_FILE holds no PEM certificate")
		}
		tlsConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return rabbitmq.New(rabbitmq.Config{URL: r.URL, TLS: tlsConfig, Logger: slog.Default()})
}
