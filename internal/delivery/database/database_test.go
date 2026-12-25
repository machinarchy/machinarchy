package database

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

type rows struct {
	resource.AgentDeliveryRepository
	poll func()
}

func (rows) OnAgentCommandQueued(func(string)) {}

func (r rows) AgentsWithQueuedCommands(context.Context, []string, time.Time) ([]string, error) {
	r.poll()
	return nil, nil
}

func serve(t *testing.T, cfg Config, registerer prometheus.Registerer) *Engine {
	t.Helper()
	cfg.Backstop = jobtest.Every
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.RegisterMetrics(registerer)
	e.connected("agent-1") // a poll asks only for connected agents
	return e
}

func TestAPanicInThePollDoesNotEndTheDelivery(t *testing.T) {
	jobtest.SurvivesPanic(t, "agent-delivery", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		return serve(t, Config{Rows: rows{poll: work}, Logger: logger}, registerer).Serve
	})
}

func TestAPanicInTheListenerDoesNotEndTheDelivery(t *testing.T) {
	jobtest.SurvivesPanic(t, "agent-delivery", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		listen := func(ctx context.Context, _ func(string)) { work(); <-ctx.Done() }
		return serve(t, Config{Rows: rows{poll: func() {}}, Listen: listen, Logger: logger}, registerer).Serve
	})
}

// A delivery whose poll panicked is not ready until a poll works again.
func TestAPanicInThePollIsNotReady(t *testing.T) {
	broken := true
	e := serve(t, Config{Rows: rows{poll: func() {
		if broken {
			panic("boom")
		}
	}}, Logger: slog.New(slog.DiscardHandler)}, nil)
	e.serving.Store(true)
	e.healthy.Store(true)
	e.poll(context.Background())
	if e.Ready() {
		t.Error("ready after a poll that panicked")
	}
	broken = false
	e.poll(context.Background())
	if !e.Ready() {
		t.Error("not ready after a poll that worked")
	}
}
