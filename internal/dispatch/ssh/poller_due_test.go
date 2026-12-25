package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// countedProgress lists running targets and counts whose output is opened.
type countedProgress struct {
	resource.DetachedTargetRepository
	targets []resource.DetachedTarget
	mu      sync.Mutex
	opened  map[resource.ID]int
}

func (c *countedProgress) ListDetachedTargets(context.Context, int) ([]resource.DetachedTarget, error) {
	return c.targets, nil
}

func (c *countedProgress) GetTargetLive(_ context.Context, _ domain.WorkspaceID, _, hostID resource.ID) (resource.LiveOutput, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.opened[hostID]++
	return resource.LiveOutput{}, nil
}

func (c *countedProgress) UpdateTargetLive(context.Context, domain.WorkspaceID, resource.ID, resource.ID, resource.LiveOutput) error {
	return nil
}

type noHosts struct{ resource.HostRepository }

func (noHosts) GetHost(context.Context, domain.WorkspaceID, resource.ID) (*resource.Host, error) {
	return nil, errors.New("unused")
}

func TestTickOpensOnlyTheOutputOfDueTargets(t *testing.T) {
	store := &countedProgress{opened: map[resource.ID]int{}}
	now := time.Now()
	for i := range 500 {
		store.targets = append(store.targets, resource.DetachedTarget{WorkspaceID: 1, OperationID: "op", HostID: resource.ID(fmt.Sprintf("host-%03d", i)),
			OperationState: resource.OperationRunning, Launch: resource.LaunchHandle{LaunchedAt: now, Deadline: now.Add(time.Hour)}})
	}
	sink := &core.Sink{Owner: "one", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: core.NewMetrics(nil)}
	p := &poller{a: &Adapter{deps: Dependencies{Hosts: noHosts{}, Profiles: noProfiles{}}, sink: sink, detached: store},
		cfg: PollConfig{MinInterval: time.Hour}.withDefaults(), now: time.Now, nextPoll: map[targetKey]time.Time{}, inFlight: map[hostKey]bool{}}
	tick := func() int {
		clear(store.opened)
		var wg sync.WaitGroup
		p.tick(t.Context(), make(chan struct{}, 16), &wg)
		wg.Wait()
		return len(store.opened)
	}
	if opened := tick(); opened != 500 {
		t.Fatalf("first tick opened %d outputs, want all 500", opened)
	}
	for _, target := range store.targets[:3] {
		p.nextPoll[targetKey{target.OperationID, target.HostID}] = now
	}
	if opened := tick(); opened != 3 {
		t.Fatalf("a tick with 3 of 500 targets due opened %d outputs", opened)
	}
}
