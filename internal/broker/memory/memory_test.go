package memory_test

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/broker/brokertest"
	"github.com/machinarchy/machinarchy/internal/broker/memory"
)

func TestContractViaBusNext(t *testing.T) {
	brokertest.Run(t, func(*testing.T) *brokertest.Harness {
		b := memory.New()
		b.AckWait = 200 * time.Millisecond
		return &brokertest.Harness{Broker: b, RedeliversOnTimeout: true,
			SendResult: func(agentID string, payload []byte) { b.DeliverResult(context.Background(), agentID, payload) }}
	})
}

func TestContract(t *testing.T) {
	brokertest.Run(t, func(*testing.T) *brokertest.Harness {
		b := memory.New()
		b.AckWait = 200 * time.Millisecond
		return &brokertest.Harness{
			Broker: b, RedeliversOnTimeout: true,
			Next: func(agentID string, wait time.Duration) (brokertest.Delivery, bool) {
				d, ok, _ := b.Next(context.Background(), agentID, wait)
				return brokertest.Delivery{Payload: d.Payload, Ack: d.Ack, Nack: d.Nack}, ok
			},
			SendResult: func(agentID string, payload []byte) { b.DeliverResult(context.Background(), agentID, payload) },
		}
	})
}
