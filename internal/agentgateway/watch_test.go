package agentgateway

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

// panickingQueue panics the first time that the gateway refreshes its
// registration and the first time that it reads the queue.
type panickingQueue struct {
	resource.AgentDeliveryRepository
	registered, read []time.Time
	contexts         []context.Context
}

func (q *panickingQueue) RegisterDeliveryReplica(ctx context.Context, _, _ string, _, _ time.Time) error {
	q.registered, q.contexts = append(q.registered, time.Now()), append(q.contexts, ctx)
	if len(q.registered) == 1 {
		panic("row with a secret")
	}
	return nil
}

func (q *panickingQueue) AgentQueueStats(ctx context.Context, _ time.Time) (commands, acks resource.AgentQueueStats, err error) {
	q.read, q.contexts = append(q.read, time.Now()), append(q.contexts, ctx)
	if len(q.read) == 1 {
		panic("row with a secret")
	}
	return commands, acks, nil
}

type namedEngine struct{ delivery.Delivery }

func (namedEngine) Name() string { return "test" }

// A panic in the watch loop of the gateway ends one pass: the next one comes at
// its interval, and nothing of the pass stays open.
func TestAPanicInTheWatchDoesNotEndTheGateway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		registry, queue := prometheus.NewRegistry(), &panickingQueue{}
		g := &Gateway{cfg: Config{Commands: queue, Delivery: namedEngine{}}, logger: logger, metrics: newMetrics(nil, "test"),
			panics: telemetry.NewJobPanics(registry, logger, "agent-gateway")}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); g.watch(ctx) }()
		time.Sleep(2*replicaHeartbeat + time.Second)
		cancel()
		<-done
		if len(queue.registered) != 2 || queue.registered[1].Sub(queue.registered[0]) != replicaHeartbeat {
			t.Errorf("registration refreshed at %v, want again after %v", queue.registered, replicaHeartbeat)
		}
		if len(queue.read) != 4 || queue.read[1].Sub(queue.read[0]) != statsEvery {
			t.Errorf("queue read at %v, want again after %v", queue.read, statsEvery)
		}
		for _, pass := range queue.contexts {
			if pass.Err() == nil {
				t.Error("the context of a pass is still open")
			}
		}
		if got := jobtest.Panics(t, registry, "agent-gateway"); got != 2 {
			t.Errorf("panics counted = %v, want 2", got)
		}
		if text := logs.String(); strings.Contains(text, "secret") || !strings.Contains(text, "goroutine") {
			t.Errorf("log = %s, want the stack and not the value", text)
		}
	})
}
