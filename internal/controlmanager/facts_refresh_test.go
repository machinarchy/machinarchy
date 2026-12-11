package controlmanager

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// factsFleet is an in-memory fleet: due keys in order, and a profile per Host.
type factsFleet struct {
	due      []resource.HostKey
	disabled map[resource.ID]bool // Access Profile ID -> disabled
	profile  map[resource.ID]resource.ID
	created  []*resource.Operation
	fail     map[domain.WorkspaceID]error // by workspace
	cutoff   time.Time
}

func (f *factsFleet) add(workspace domain.WorkspaceID, profile resource.ID, n int) {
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

func (f *factsFleet) GetHost(_ context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	profile, ok := f.profile[id]
	if !ok {
		return nil, resource.ErrHostNotFound
	}
	return &resource.Host{Metadata: resource.HostMetadata{ID: id, WorkspaceID: workspace, Name: "h-" + string(id), Generation: 1},
		Spec: resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile}}, nil
}

func (f *factsFleet) GetAccessProfile(_ context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	return &resource.AccessProfile{ID: id, WorkspaceID: workspace, CurrentRevision: 3}, nil
}

func (f *factsFleet) GetAccessProfileRevision(_ context.Context, _ domain.WorkspaceID, id resource.ID, revision uint64) (*resource.AccessProfileRevision, error) {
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

// ListHostKeys returns the first Host of the first workspace after the cursor.
func (f *factsFleet) ListHostKeys(_ context.Context, cursor resource.HostKeyCursor) ([]resource.HostKey, error) {
	for _, key := range f.due {
		if key.WorkspaceID > cursor.AfterWorkspaceID || key.WorkspaceID == cursor.AfterWorkspaceID && string(key.ID) > cursor.AfterID {
			return []resource.HostKey{key}, nil
		}
	}
	return nil, nil
}

// refreshAll steps every listed workspace, as the engine does.
func refreshAll(ctx context.Context, r *FactsRefresher) error {
	keys, err := r.List(context.Background(), ResourceKey{Kind: r.Kind()}, factsPageSize)
	if err != nil {
		return err
	}
	var failed []error
	for _, key := range keys {
		if _, err := r.Reconcile(ctx, key); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

const (
	agentProfile    resource.ID = "00000000-0000-4000-9000-000000000001"
	sshProfile      resource.ID = "00000000-0000-4000-9000-000000000002"
	disabledProfile resource.ID = "00000000-0000-4000-9000-000000000003"
)

func newFactsFleet(t *testing.T) (*factsFleet, *FactsRefresher) {
	t.Helper()
	f := &factsFleet{profile: map[resource.ID]resource.ID{}, disabled: map[resource.ID]bool{disabledProfile: true}, fail: map[domain.WorkspaceID]error{}}
	r, err := NewFactsRefresher(FactsRefresherDependencies{Due: f, Hosts: f, Profiles: f, Operations: f, Agents: true}, 24*time.Hour)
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

	if err := refreshAll(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if !f.cutoff.Equal(now.Add(-24 * time.Hour)) {
		t.Errorf("cutoff = %s", f.cutoff)
	}
	var sizes []int
	for _, op := range f.created {
		sizes = append(sizes, len(op.Spec.Targets))
		if op.CreatedBy != (resource.ActorRef{}) || op.Spec.Task.Name != "system.facts" ||
			op.Status.State != resource.OperationQueued || op.Spec.Targets[0].AccessProfileRevision != 3 {
			t.Errorf("operation = %+v %+v", op, op.Spec.Task)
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
}

func TestFactsRefreshWithNothingToDoCreatesNothing(t *testing.T) {
	t.Parallel()
	f, r := newFactsFleet(t)
	f.add(1, sshProfile, 3)
	if err := refreshAll(context.Background(), r); err != nil || len(f.created) != 0 {
		t.Fatalf("refresh = %v with %d Operations", err, len(f.created))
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
		if err := refreshAll(context.Background(), r); err != nil || len(f.created) != 1 {
			t.Fatalf("%s: refresh = %v with %d Operations", name, err, len(f.created))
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

func TestFactsRefreshFailures(t *testing.T) {
	t.Parallel()
	f, r := newFactsFleet(t)
	f.add(1, agentProfile, 1)
	f.add(2, agentProfile, 1)
	broken := errors.New("stale snapshot")
	f.fail[1] = broken
	if err := refreshAll(context.Background(), r); !errors.Is(err, broken) {
		t.Fatalf("refresh = %v", err)
	}
	if len(f.created) != 1 || f.created[0].WorkspaceID != 2 {
		t.Fatalf("created %d Operations", len(f.created))
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := refreshAll(cancelled, r); !errors.Is(err, context.Canceled) || len(f.created) != 1 {
		t.Fatalf("cancelled refresh = %v", err)
	}
}

// The refresh is a controller with one key per workspace that asks to run
// again after its cadence.
func TestFactsRefreshIsKeyedPerWorkspace(t *testing.T) {
	t.Parallel()
	f, r := newFactsFleet(t)
	f.add(1, agentProfile, 3)
	f.add(4, agentProfile, 1)
	f.add(9, agentProfile, 1)
	first, err := r.List(context.Background(), ResourceKey{Kind: r.Kind()}, 2)
	if err != nil || len(first) != 2 || first[0].WorkspaceID != 1 || first[1].WorkspaceID != 4 {
		t.Fatalf("first page = %v, %v", first, err)
	}
	rest, err := r.List(context.Background(), first[1], 2)
	if err != nil || len(rest) != 1 || rest[0].WorkspaceID != 9 {
		t.Fatalf("second page = %v, %v", rest, err)
	}
	result, err := r.Reconcile(context.Background(), first[1])
	if err != nil || result.RequeueAfter != factsCadence || len(f.created) != 1 || f.created[0].WorkspaceID != 4 ||
		len(f.created[0].Spec.Targets) != 1 {
		t.Fatalf("Reconcile() = %+v, %v, created %d", result, err, len(f.created))
	}
}

func TestNewFactsRefresherNeedsAnInterval(t *testing.T) {
	t.Parallel()
	f := &factsFleet{}
	if _, err := NewFactsRefresher(FactsRefresherDependencies{Due: f, Hosts: f, Profiles: f, Operations: f, Agents: true}, 0); err == nil {
		t.Fatal("a zero interval was accepted")
	}
}
