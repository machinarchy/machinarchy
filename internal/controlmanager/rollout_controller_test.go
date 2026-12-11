package controlmanager

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type fakeRollouts struct {
	rollout *resource.ConfigRollout
	err     error
}

func (f fakeRollouts) ListActiveConfigRolloutKeys(context.Context, resource.ConfigRolloutKey, int) ([]resource.ConfigRolloutKey, error) {
	return []resource.ConfigRolloutKey{{WorkspaceID: 1, ID: "r"}}, nil
}

func (f fakeRollouts) StepConfigRollout(context.Context, domain.WorkspaceID, resource.ID, time.Time) (*resource.ConfigRollout, bool, error) {
	return f.rollout, false, f.err
}

func TestRolloutControllerRequeue(t *testing.T) {
	id, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	key := ResourceKey{Kind: RolloutResourceKind, WorkspaceID: 1, ID: string(id)}
	in := func(state resource.ConfigRolloutState, hosts ...resource.ConfigRolloutHost) *resource.ConfigRollout {
		return &resource.ConfigRollout{State: state, Hosts: hosts}
	}
	released := resource.ConfigRolloutHost{State: resource.RolloutHostReleased}
	for name, test := range map[string]struct {
		rollout *resource.ConfigRollout
		want    time.Duration
	}{
		"gone":                  {nil, 0},
		"running":               {in(resource.RolloutRunning), rolloutRequeue},
		"paused":                {in(resource.RolloutPaused), rolloutIdle},
		"waiting for approval":  {in(resource.RolloutPendingApproval), rolloutIdle},
		"completed":             {in(resource.RolloutCompleted), 0},
		"aborted with a result": {in(resource.RolloutAborted, released), rolloutRequeue},
	} {
		fake := fakeRollouts{rollout: test.rollout}
		c, err := NewRolloutController(RolloutControllerDependencies{Rollouts: fake, Stepper: fake})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := c.Reconcile(context.Background(), key); err != nil || got.RequeueAfter != test.want {
			t.Errorf("%s: requeue = %v, %v; want %v", name, got.RequeueAfter, err, test.want)
		}
	}
	failing := fakeRollouts{err: errors.New("storage")}
	c, err := NewRolloutController(RolloutControllerDependencies{Rollouts: failing, Stepper: failing})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Reconcile(context.Background(), key); err == nil {
		t.Error("a failed step was not reported for retry")
	}
}
