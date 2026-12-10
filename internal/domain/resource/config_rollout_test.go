package resource

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func rolloutInput(t *testing.T, hosts int) (*ConfigAssignment, *ConfigPlan, map[ID][]ConfigRolloutItem) {
	t.Helper()
	newID := func() ID {
		id, err := NewResourceID()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	assignment := &ConfigAssignment{ID: newID(), WorkspaceID: 1, ResourceVersion: 3,
		ConfigAssignmentSpec: ConfigAssignmentSpec{Mode: ModeDetect}}
	plan := &ConfigPlan{ID: newID(), WorkspaceID: 1, AssignmentID: assignment.ID, AssignmentVersion: 3}
	changes := map[ID][]ConfigRolloutItem{}
	for range hosts {
		id := newID()
		plan.Hosts = append(plan.Hosts, ConfigPlanHost{Target: OperationTargetSpec{HostID: id}})
		changes[id] = []ConfigRolloutItem{{ID: "motd", Fingerprint: "f"}}
	}
	// A compliant Host of the plan is not part of the rollout.
	plan.Hosts = slices.Insert(plan.Hosts, 1, ConfigPlanHost{Target: OperationTargetSpec{HostID: newID()}})
	return assignment, plan, changes
}

func TestNewConfigRollout(t *testing.T) {
	assignment, plan, changes := rolloutInput(t, 5)
	now := time.Now()
	rollout, err := NewConfigRollout(assignment, plan, changes, ConfigRolloutSettings{BatchSize: 2}, ActorRef{UserID: 1}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := rollout.Validate(); err != nil {
		t.Fatal(err)
	}
	if rollout.State != RolloutRunning || rollout.FailureThreshold != 1 || rollout.ReleasedBatch != 0 ||
		!rollout.ExpiresAt.Equal(now.Add(ConfigRolloutLifetime)) {
		t.Fatalf("new rollout = %+v", rollout)
	}
	var batches []int
	var order []ID
	for _, host := range rollout.Hosts {
		batches, order = append(batches, host.Batch), append(order, host.Target.HostID)
	}
	var planned []ID
	for _, host := range plan.Hosts {
		if changes[host.Target.HostID] != nil {
			planned = append(planned, host.Target.HostID)
		}
	}
	if !slices.Equal(batches, []int{1, 1, 2, 2, 3}) || !slices.Equal(order, planned) {
		t.Fatalf("batches = %v, order = %v, want plan order %v", batches, order, planned)
	}

	rollout.ReleasedBatch = 2
	rollout.Hosts[0].State, rollout.Hosts[1].State = RolloutHostSucceeded, RolloutHostFailed
	rollout.Hosts[2].State, rollout.Hosts[3].State = RolloutHostSucceeded, RolloutHostReleased
	want := []ConfigRolloutBatch{
		{Number: 1, State: RolloutBatchFinished, Hosts: 2, Succeeded: 1, Failed: 1},
		{Number: 2, State: RolloutBatchRunning, Hosts: 2, Succeeded: 1},
		{Number: 3, State: RolloutBatchPending, Hosts: 1},
	}
	if got := rollout.Batches(); !slices.Equal(got, want) {
		t.Fatalf("batches = %+v", got)
	}
}

func TestNewConfigRolloutRefuses(t *testing.T) {
	for name, test := range map[string]struct {
		edit     func(*ConfigAssignment, *ConfigPlan, map[ID][]ConfigRolloutItem)
		settings ConfigRolloutSettings
		want     error
	}{
		"no batch size":        {settings: ConfigRolloutSettings{}, want: domain.ErrInvalidInput},
		"negative batch size":  {settings: ConfigRolloutSettings{BatchSize: -1}, want: domain.ErrInvalidInput},
		"batch above hosts":    {settings: ConfigRolloutSettings{BatchSize: 4}, want: domain.ErrInvalidInput},
		"negative threshold":   {settings: ConfigRolloutSettings{BatchSize: 1, FailureThreshold: -1}, want: domain.ErrInvalidInput},
		"threshold over hosts": {settings: ConfigRolloutSettings{BatchSize: 1, FailureThreshold: 4}, want: domain.ErrInvalidInput},
		"enforce mode": {settings: ConfigRolloutSettings{BatchSize: 1}, want: domain.ErrInvalidInput,
			edit: func(a *ConfigAssignment, _ *ConfigPlan, _ map[ID][]ConfigRolloutItem) { a.Mode = ModeEnforce }},
		"changed assignment": {settings: ConfigRolloutSettings{BatchSize: 1}, want: ErrConflict,
			edit: func(a *ConfigAssignment, _ *ConfigPlan, _ map[ID][]ConfigRolloutItem) { a.ResourceVersion++ }},
		"host outside the plan": {settings: ConfigRolloutSettings{BatchSize: 1}, want: ErrInvalidResource,
			edit: func(_ *ConfigAssignment, p *ConfigPlan, _ map[ID][]ConfigRolloutItem) { p.Hosts = p.Hosts[:2] }},
		"nothing to change": {settings: ConfigRolloutSettings{BatchSize: 1}, want: domain.ErrInvalidInput,
			edit: func(_ *ConfigAssignment, _ *ConfigPlan, c map[ID][]ConfigRolloutItem) { clear(c) }},
	} {
		t.Run(name, func(t *testing.T) {
			assignment, plan, changes := rolloutInput(t, 3)
			if test.edit != nil {
				test.edit(assignment, plan, changes)
			}
			if _, err := NewConfigRollout(assignment, plan, changes, test.settings, ActorRef{UserID: 1}, nil, time.Now()); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}
