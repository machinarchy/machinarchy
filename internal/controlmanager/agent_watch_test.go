package controlmanager_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type endedLeases struct {
	asked []time.Time // after, until, after, until, …
}

func (s *endedLeases) HostsWithEndedAgentLease(_ context.Context, after, until time.Time) ([]resource.HostKey, error) {
	s.asked = append(s.asked, after, until)
	return []resource.HostKey{{WorkspaceID: 1, ID: "h1"}}, nil
}

type someoneElse struct{ resource.LeaseStore }

func (someoneElse) AcquireResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	return lease, false, nil
}

// The look for agents that are gone waits one lease after the start, then
// sees every ended lease once, and after that the new ones. One server does it.
func TestAgentLeaseWatchLooks(t *testing.T) {
	t.Parallel()
	ctx, start := context.Background(), time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	source := &endedLeases{}
	var checked []controlmanager.ResourceKey
	watch := controlmanager.NewAgentLeaseWatch(source, 15*time.Second, start.Add(time.Minute))
	ask := func(key controlmanager.ResourceKey) { checked = append(checked, key) }
	at := func(after time.Duration) {
		t.Helper()
		if err := watch.Look(ctx, start.Add(after), nil, "me", ask); err != nil {
			t.Fatal(err)
		}
	}
	at(30 * time.Second)
	if len(source.asked) != 0 || len(checked) != 0 {
		t.Fatalf("looked before the agents had one lease to come back: %v", source.asked)
	}
	at(time.Minute)
	at(75 * time.Second)
	want := []time.Time{{}, start.Add(time.Minute), start.Add(time.Minute - 5*time.Second), start.Add(75 * time.Second)}
	if !slices.Equal(source.asked, want) {
		t.Fatalf("windows = %v, want %v", source.asked, want)
	}
	if want := (controlmanager.ResourceKey{Kind: controlmanager.HostResourceKind, WorkspaceID: 1, ID: "h1"}); len(checked) != 2 || checked[0] != want {
		t.Fatalf("checked = %v", checked)
	}
	// Another server holds it: nothing is read, and the next own look sees all.
	if err := watch.Look(ctx, start.Add(90*time.Second), someoneElse{}, "me", ask); err != nil || len(source.asked) != 4 {
		t.Fatalf("a look beside another server = %v, %v", source.asked, err)
	}
	at(105 * time.Second)
	if !source.asked[4].IsZero() {
		t.Fatalf("after another server held the look, it looked from %v", source.asked[4])
	}
}
