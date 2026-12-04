package dispatch_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources"
)

// flakyCommandStore loses one command write, as a replica that dies there
// does.
type flakyCommandStore struct {
	*resources.Store
	failed atomic.Bool
}

func (s *flakyCommandStore) DispatchCapabilityTarget(ctx context.Context, c resource.AgentCommand) error {
	if s.failed.CompareAndSwap(false, true) {
		return errors.New("lost before the command was written")
	}
	return s.Store.DispatchCapabilityTarget(ctx, c)
}

// An agent target becomes Running only together with its command: losing that
// write leaves it Pending, and it is dispatched again instead of ending
// dispatch_lost with nothing ever sent.
func TestCapabilityTargetIsClaimedWithItsCommand(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	flaky := &flakyCommandStore{Store: e.stores.Operations.(*resources.Store)}
	e.stores.Operations = flaky
	web := e.host("web", "agent-web")
	id := e.submit(30, web)
	e.start()
	request := e.waitRequests(1)[0]
	if !flaky.failed.Load() {
		t.Fatal("the first command write did not fail")
	}
	if err := e.result(request, agentv1.StatusSucceeded, "", `{"active_state":"active"}`); err != nil {
		t.Fatal(err)
	}
	if got := target(e.waitTerminal(id), web); got.State != resource.TargetSucceeded {
		t.Fatalf("target %+v", got)
	}
}
