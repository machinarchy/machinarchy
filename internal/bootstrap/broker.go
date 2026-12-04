package bootstrap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"os"

	"github.com/nats-io/nats.go"

	"github.com/machinarchy/machinarchy/internal/broker"
	natsbroker "github.com/machinarchy/machinarchy/internal/broker/nats"
	"github.com/machinarchy/machinarchy/internal/broker/rabbitmq"
	"github.com/machinarchy/machinarchy/internal/config"
	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/delivery/brokered"
	"github.com/machinarchy/machinarchy/internal/delivery/database"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// newDelivery builds the delivery engine: from the database, or through the
// broker MACHINARCHY_BROKER_ENGINE names (ADR-082).
func newDelivery(cfg config.AgentGatewayConfig, rows resource.AgentDeliveryRepository,
	listen func(context.Context, func(string))) (delivery.Delivery, error) {
	if cfg.Broker.Engine == "" {
		return database.New(database.Config{Rows: rows, Listen: listen, Logger: slog.Default()})
	}
	bus, err := newBroker(cfg)
	if err != nil {
		return nil, err
	}
	return brokered.New(brokered.Config{Name: string(cfg.Broker.Engine), Broker: bus, Rows: rows, Logger: slog.Default()})
}

// newBroker builds the broker selected by MACHINARCHY_BROKER_ENGINE.
func newBroker(cfg config.AgentGatewayConfig) (broker.Broker, error) {
	switch cfg.Broker.Engine {
	case config.BrokerNATS:
		return newNATSBroker(cfg)
	case config.BrokerRabbitMQ:
		return newRabbitMQBroker(cfg.Broker.RabbitMQ)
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
	return natsbroker.New(natsbroker.Config{URL: n.URL, Options: options, Logger: slog.Default()})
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
