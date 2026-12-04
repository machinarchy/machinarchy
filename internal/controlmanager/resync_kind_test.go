package controlmanager

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const widgetKind ResourceKind = "widget"

// kindLeases records resync leases by lease ID and can leave one of them
// with another replica.
type kindLeases struct {
	mu                 sync.Mutex
	heldElsewhere      string
	acquired, released []string
}

func (l *kindLeases) AcquireResourceLease(_ context.Context, lease resource.Lease, now time.Time, ttl time.Duration) (resource.Lease, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if lease.Kind == "resync" {
		if lease.ID == l.heldElsewhere {
			return lease, false, nil
		}
		l.acquired = append(l.acquired, lease.ID)
	}
	lease.Token, lease.ExpiresAt = 1, now.Add(ttl)
	return lease, true, nil
}
func (l *kindLeases) RenewResourceLease(_ context.Context, lease resource.Lease, now time.Time, ttl time.Duration) (resource.Lease, bool, error) {
	lease.ExpiresAt = now.Add(ttl)
	return lease, true, nil
}
func (l *kindLeases) ReleaseResourceLease(_ context.Context, lease resource.Lease) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if lease.Kind == "resync" {
		l.released = append(l.released, lease.ID)
	}
	return nil
}

// pagedLister serves keys, which must be in (WorkspaceID, ID) order.
func pagedLister(keys []ResourceKey) func(context.Context, ResourceKey, int) ([]ResourceKey, error) {
	return func(_ context.Context, after ResourceKey, limit int) ([]ResourceKey, error) {
		var page []ResourceKey
		for _, key := range keys {
			if key.WorkspaceID > after.WorkspaceID || key.WorkspaceID == after.WorkspaceID && key.ID > after.ID {
				if page = append(page, key); len(page) == limit {
					break
				}
			}
		}
		return page, nil
	}
}

// TestRegisteredKindResyncsUnderItsOwnLease: a new kind is scanned without
// engine changes, page by page and across workspaces. It cannot queue
// another kind, and a scan lease held elsewhere stops only its own kind.
func TestRegisteredKindResyncsUnderItsOwnLease(t *testing.T) {
	for _, heldElsewhere := range []string{"", string(HostResourceKind)} {
		t.Run("held="+heldElsewhere, func(t *testing.T) {
			hostID, _ := resource.NewResourceID()
			engine := newTestEngine(t, &fakeHostKeys{keys: []resource.HostKey{{WorkspaceID: 1, ID: hostID}}}, &fakeOutbox{}, 2)
			leases := &kindLeases{heldElsewhere: heldElsewhere}
			engine.deps.Leases = leases
			engine.cfg.PageSize = 2
			var mu sync.Mutex
			seen := map[ResourceKey]bool{}
			record := func(_ context.Context, key ResourceKey) (ReconcileResult, error) {
				mu.Lock()
				defer mu.Unlock()
				seen[key] = true
				return ReconcileResult{}, nil
			}
			replaceHostController(engine, controllerFunc{name: "host", kind: HostResourceKind, run: record})
			if err := engine.Register(controllerFunc{name: "widget", kind: widgetKind, run: record, list: pagedLister([]ResourceKey{
				{Kind: widgetKind, WorkspaceID: 1, ID: "a"},
				{Kind: widgetKind, WorkspaceID: 1, ID: "b"},
				{Kind: HostResourceKind, WorkspaceID: 7, ID: "c"}, // wrong kind: the engine overrides it
			})}); err != nil {
				t.Fatal(err)
			}
			want := []ResourceKey{{widgetKind, 1, "a"}, {widgetKind, 1, "b"}, {widgetKind, 7, "c"}}
			kinds := []string{string(widgetKind)}
			if heldElsewhere == "" {
				want = append(want, ResourceKey{HostResourceKind, 1, string(hostID)})
				kinds = []string{string(HostResourceKind), string(widgetKind)}
			}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- engine.Start(ctx) }()
			deadline := time.Now().Add(3 * time.Second)
			for {
				mu.Lock()
				count := len(seen)
				mu.Unlock()
				if count >= len(want) {
					break
				}
				if time.Now().After(deadline) {
					cancel()
					t.Fatalf("reconciled %d keys, want %d", count, len(want))
				}
				time.Sleep(5 * time.Millisecond) // poll interval of a deadline-bounded wait
			}
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}

			if len(seen) != len(want) {
				t.Errorf("reconciled %v, want %v", seen, want)
			}
			for _, key := range want {
				if !seen[key] {
					t.Errorf("%+v was not reconciled", key)
				}
			}
			slices.Sort(leases.acquired)
			slices.Sort(leases.released)
			if !slices.Equal(leases.acquired, kinds) || !slices.Equal(leases.released, kinds) {
				t.Errorf("resync leases acquired %v, released %v, want %v", leases.acquired, leases.released, kinds)
			}
		})
	}
}

// TestStartupFailsAndReleasesLeasesWhenAListerFails: no kind may be reported
// ready without its first scan.
func TestStartupFailsAndReleasesLeasesWhenAListerFails(t *testing.T) {
	engine := newTestEngine(t, &fakeHostKeys{}, &fakeOutbox{}, 1)
	leases := &kindLeases{}
	engine.deps.Leases = leases
	broken := errors.New("list failed")
	if err := engine.Register(controllerFunc{name: "widget", kind: widgetKind, list: func(context.Context, ResourceKey, int) ([]ResourceKey, error) {
		return nil, broken
	}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := engine.Start(ctx); !errors.Is(err, broken) {
		t.Fatalf("start error = %v, want %v", err, broken)
	}
	if engine.CheckReadiness(context.Background()) == nil {
		t.Error("ready after a failed startup scan")
	}
	slices.Sort(leases.acquired)
	slices.Sort(leases.released)
	if !slices.Equal(leases.acquired, leases.released) {
		t.Errorf("resync leases acquired %v but released %v", leases.acquired, leases.released)
	}
}
