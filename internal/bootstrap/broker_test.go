package bootstrap

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/broker"
	natsbroker "github.com/machinarchy/machinarchy/internal/broker/nats"
	"github.com/machinarchy/machinarchy/internal/broker/rabbitmq"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

func TestNewBrokerSelectsTheEngine(t *testing.T) {
	cases := map[string]struct {
		cfg  bootconfig.BrokerConfig
		want func(broker.Broker) bool
	}{
		"nats": {bootconfig.BrokerConfig{Engine: bootconfig.BrokerNATS, NATS: bootconfig.NATSConfig{URL: "nats://127.0.0.1:4222"}},
			func(b broker.Broker) bool { _, ok := b.(*natsbroker.Broker); return ok }},
		"rabbitmq": {bootconfig.BrokerConfig{Engine: bootconfig.BrokerRabbitMQ, RabbitMQ: bootconfig.RabbitMQConfig{URL: "amqp://127.0.0.1:5672"}},
			func(b broker.Broker) bool { _, ok := b.(*rabbitmq.Broker); return ok }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			b, err := newBroker(bootconfig.AgentGatewayConfig{Broker: tc.cfg}, nil)
			if err != nil || !tc.want(b) {
				t.Fatalf("newBroker = %T, %v", b, err)
			}
		})
	}
	if _, err := newBroker(bootconfig.AgentGatewayConfig{Broker: bootconfig.BrokerConfig{Engine: "kafka"}}, nil); err == nil {
		t.Fatal("unknown engine accepted")
	}
	bad := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(bad, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newBroker(bootconfig.AgentGatewayConfig{Broker: bootconfig.BrokerConfig{Engine: bootconfig.BrokerRabbitMQ,
		RabbitMQ: bootconfig.RabbitMQConfig{URL: "amqps://mq:5671", CAFile: bad}}}, nil); err == nil {
		t.Fatal("a CA file without a certificate was accepted")
	}
}

// unusedRows is the command store of an engine that is only built.
type unusedRows struct {
	resource.AgentDeliveryRepository
}

func (unusedRows) OnAgentCommandQueued(func(string)) {}

// TestNewDeliverySelectsTheEngine: no broker engine means delivery from the
// database; a named one means delivery through that broker (ADR-082).
func TestNewDeliverySelectsTheEngine(t *testing.T) {
	rows := unusedRows{}
	for want, cfg := range map[string]bootconfig.BrokerConfig{
		"database": {},
		"nats":     {Engine: bootconfig.BrokerNATS, NATS: bootconfig.NATSConfig{URL: "nats://127.0.0.1:4222"}},
		"rabbitmq": {Engine: bootconfig.BrokerRabbitMQ, RabbitMQ: bootconfig.RabbitMQConfig{URL: "amqp://127.0.0.1:5672"}},
	} {
		d, err := newDelivery(bootconfig.AgentGatewayConfig{Broker: cfg}, rows, prometheus.NewRegistry(), nil)
		if err != nil || d.Name() != want {
			t.Fatalf("newDelivery(%q) = %v, %v", want, d, err)
		}
	}
	if _, err := newDelivery(bootconfig.AgentGatewayConfig{Broker: bootconfig.BrokerConfig{Engine: "memory"}}, rows, nil, nil); err == nil {
		t.Fatal("removed memory engine accepted")
	}
}
