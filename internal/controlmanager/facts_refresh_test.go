package controlmanager

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// factsFleet is an in-memory fleet: due keys in order, and a profile per Host.
type factsFleet struct {
	due      []resource.HostKey
	disabled map[resource.ID]bool // Access Profile ID -> disabled
	profile  map[resource.ID]resource.ID
	created  []*resource.Operation
	fail     map[int]error // by workspace
	cutoff   time.Time

	leaseHeld          bool
	acquired, released int
}

func (f *factsFleet) add(workspace int, profile resource.ID, n int) {
	for range n {
		id := resource.ID(fmt.Sprintf("00000000-0000-4000-8000-%012d", len(f.due)+1))
		f.due = append(f.due, resource.HostKey{WorkspaceID: workspace, ID: id})
		f.profile[id] = profile
	}
}

func (f *factsFleet) ListHostsDueForFacts(ctx context.Context, cutoff time.Time, unbound bool, after resource.HostKey, limit int) ([]resource.FactsDueHost, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.cutoff = cutoff
	var out []resource.FactsDueHost
	for _, key := range f.due {
		if len(out) < limit && (key.WorkspaceID > after.WorkspaceID || key.WorkspaceID == after.WorkspaceID && key.ID > after.ID) {
			bound := f.profile[key.ID] == agentProfile
			if bound || unbound {
				out = append(out, resource.FactsDueHost{HostKey: key, AgentBound: bound})
			}
		}
	}
	return out, nil
}

func (f *factsFleet) GetHost(_ context.Context, workspace int, id resource.ID) (*resource.Host, error) {
	profile, ok := f.profile[id]
	if !ok {
		return nil, resource.ErrHostNotFound
	}
	return &resource.Host{Metadata: resource.HostMetadata{ID: id, WorkspaceID: workspace, Name: "h-" + string(id), Generation: 1},
		Spec: resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile}}, nil
}

func (f *factsFleet) GetAccessProfile(_ context.Context, workspace int, id resource.ID) (*resource.AccessProfile, error) {
	return &resource.AccessProfile{ID: id, WorkspaceID: workspace, CurrentRevision: 3}, nil
}

func (f *factsFleet) GetAccessProfileRevision(_ context.Context, _ int, id resource.ID, revision uint64) (*resource.AccessProfileRevision, error) {
	connector := resource.ConnectorAgent
	if id == sshProfile {
		connector = resource.ConnectorSSH
	}
	return &resource.AccessProfileRevision{ProfileID: id, Revision: revision,
		Spec: resource.AccessProfileSpec{Connector: connector, Enabled: !f.disabled[id]}}, nil
}

func (f *factsFleet) CreateOperation(_ context.Context, op *resource.Operation) error {
	if err := f.fail[op.WorkspaceID]; err != nil {
		return err
	}
	f.created = append(f.created, op)
	return nil
}

func (f *factsFleet) AcquireResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	if f.leaseHeld {
		return lease, false, nil
	}
	f.acquired++
	return lease, true, nil
}

func (f *factsFleet) RenewResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	return lease, true, nil
}

func (f *factsFleet) ReleaseResourceLease(context.Context, resource.Lease) error {
	f.released++
	return nil
}

const (
	agentProfile    resource.ID = "00000000-0000-4000-9000-000000000001"
	sshProfile      resource.ID = "00000000-0000-4000-9000-000000000002"
	disabledProfile resource.ID = "00000000-0000-4000-9000-000000000003"
)

func newFactsFleet(t *testing.T) (*factsFleet, *FactsRefresher) {
	t.Helper()
	f := &factsFleet{profile: map[resource.ID]resource.ID{}, disabled: map[resource.ID]bool{disabledProfile: true}, fail: map[int]error{}}
	r, err := NewFactsRefresher(FactsRefresherDependencies{Due: f, Hosts: f, Profiles: f, Operations: f, Leases: f, Agents: true}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return f, r
}

func TestFactsRefreshSubmitsBoundedSystemOperations(t *testing.T) {
	t.Parallel()
	f, r := newFactsFleet(t)
	now := time.Now()
	r.now = func() time.Time { return now }
	// More ineligible Hosts than one page come first: they must not hide the
	// eligible ones behind them.
	f.add(1, sshProfile, factsPageSize+5)
	f.add(1, disabledProfile, 1)
	f.add(1, agentProfile, resource.MaxOperationTargets+7)
	f.add(2, agentProfile, 2)
	gone := f.due[len(f.due)-1].ID
	delete(f.profile, gone)

	if err := r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.cutoff.Equal(now.Add(-24 * time.Hour)) {
		t.Errorf("cutoff = %s", f.cutoff)
	}
	var sizes []int
	for _, op := range f.created {
		sizes = append(sizes, len(op.Spec.Targets))
		if op.CreatedBy != (resource.ActorRef{}) || op.Kind != resource.OperationKindCapability || op.Spec.Capability.Name != "system.facts" ||
			op.Status.State != resource.OperationQueued || op.Spec.Targets[0].AccessProfileRevision != 3 {
			t.Errorf("operation = %+v %+v", op, op.Spec.Capability)
		}
		for _, target := range op.Spec.Targets {
			if f.profile[target.HostID] != agentProfile {
				t.Errorf("Host %s is not eligible", target.HostID)
			}
		}
	}
	if want := []int{resource.MaxOperationTargets, 1}; !slices.Equal(sizes, want) {
		t.Fatalf("targets per Operation = %v, want %v", sizes, want)
	}
	if f.acquired != 1 || f.released != 1 {
		t.Errorf("lease acquired %d, released %d", f.acquired, f.released)
	}
}

func TestFactsRefreshWithNothingToDoCreatesNothing(t *testing.T) {
	t.Parallel()
	f, r := newFactsFleet(t)
	f.add(1, sshProfile, 3)
	if err := r.Once(context.Background()); err != nil || len(f.created) != 0 {
		t.Fatalf("Once() = %v with %d Operations", err, len(f.created))
	}
}

// SSH Hosts are refreshed only with their own opt-in, which also works
// without the agent gateway.
func TestFactsRefreshSSHNeedsItsOptIn(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ agents, ssh bool }{"both": {true, true}, "ssh only": {false, true}, "agents only": {true, false}} {
		f, r := newFactsFleet(t)
		r.deps.Agents, r.deps.SSH = tc.agents, tc.ssh
		f.add(1, sshProfile, 2)
		f.add(1, agentProfile, 3)
		if err := r.Once(context.Background()); err != nil || len(f.created) != 1 {
			t.Fatalf("%s: Once() = %v with %d Operations", name, err, len(f.created))
		}
		got := map[resource.ID]int{}
		for _, target := range f.created[0].Spec.Targets {
			got[f.profile[target.HostID]]++
		}
		want := map[resource.ID]int{}
		if tc.agents {
			want[agentProfile] = 3
		}
		if tc.ssh {
			want[sshProfile] = 2
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: targets = %v, want %v", name, got, want)
		}
	}
}

func TestFactsRefreshWaitsForTheLease(t *testing.T) {
	t.Parallel()
	f, r := newFactsFleet(t)
	f.add(1, agentProfile, 1)
	f.leaseHeld = true
	if err := r.Once(context.Background()); err != nil || len(f.created) != 0 || f.released != 0 {
		t.Fatalf("Once() = %v with %d Operations", err, len(f.created))
	}
}

func TestFactsRefreshFailures(t *testing.T) {
	t.Parallel()
	f, r := newFactsFleet(t)
	f.add(1, agentProfile, 1)
	f.add(2, agentProfile, 1)
	broken := errors.New("stale snapshot")
	f.fail[1] = broken
	if err := r.Once(context.Background()); !errors.Is(err, broken) {
		t.Fatalf("Once() = %v", err)
	}
	if len(f.created) != 1 || f.created[0].WorkspaceID != 2 || f.released != 1 {
		t.Fatalf("created %d Operations, released %d", len(f.created), f.released)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.Once(cancelled); !errors.Is(err, context.Canceled) || len(f.created) != 1 || f.released != 2 {
		t.Fatalf("cancelled Once() = %v, released %d", err, f.released)
	}
}

func TestFactsRefreshStartStopsWithItsContext(t *testing.T) {
	t.Parallel()
	f, r := newFactsFleet(t)
	r.every = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Start(ctx) }()
	select {
	case err := <-done:
		if err != nil || f.acquired == 0 {
			t.Fatalf("Start() = %v after %d sweeps", err, f.acquired)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start() did not stop")
	}
}

func TestNewFactsRefresherNeedsAnInterval(t *testing.T) {
	t.Parallel()
	f := &factsFleet{}
	if _, err := NewFactsRefresher(FactsRefresherDependencies{Due: f, Hosts: f, Profiles: f, Operations: f, Agents: true}, 0); err == nil {
		t.Fatal("a zero interval was accepted")
	}
}
