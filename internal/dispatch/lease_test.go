package dispatch_test

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
	"github.com/machinarchy/machinarchy/internal/testutil/operationstest"
)

type slowConnector struct {
	scriptedConnector
	took time.Duration
	runs atomic.Int32
}

func (c *slowConnector) Execute(ctx context.Context, _ *resource.Host, _ *resource.AccessProfileRevision, _ string, _ []string) (executortest.Result, error) {
	c.runs.Add(1)
	select {
	case <-time.After(c.took):
		return executortest.Result{}, nil
	case <-ctx.Done():
		return executortest.Result{}, ctx.Err()
	}
}

// A command longer than the configured lease keeps it by renewing: the
// target is not taken for lost and the command runs once.
func TestCommandOutlivingTheLeaseRunsOnce(t *testing.T) {
	e := newEnv(t)
	op := e.submit(30, "slow-1")
	const lease = time.Second
	connector := &slowConnector{took: 3 * lease}
	stack, err := operationstest.Start(dispatch.Dependencies{Operations: e.stores.Operations,
		Hosts: e.stores.ResourceHosts, Profiles: e.stores.ResourceProfiles, Connector: connector, Executor: executortest.Scripted{Program: connector}, LeaseTTL: lease,
		ExecutionPolicy: func() domain.ExecutionPolicy { return e.policy },
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil))}, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer stack.Stop()
	e.await(op.ID, resource.OperationSucceeded)
	if runs := connector.runs.Load(); runs != 1 {
		t.Fatalf("command ran %d times", runs)
	}
}
