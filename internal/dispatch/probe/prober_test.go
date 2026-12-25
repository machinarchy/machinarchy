package probe

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type noHosts struct{}

func (noHosts) GetHost(context.Context, domain.WorkspaceID, resource.ID) (*resource.Host, error) {
	return nil, resource.ErrHostNotFound
}

type noChecker struct{}

func (noChecker) ReconcileHost(context.Context, *resource.Host) (resource.HostObservation, error) {
	return resource.HostObservation{}, nil
}

func key(id string) resource.HostKey { return resource.HostKey{WorkspaceID: 1, ID: resource.ID(id)} }

// At most one probe per Host is queued or running, new and changed Hosts go
// first, and a full queue refuses.
func TestQueueCoalescesAndPrefersUrgentHosts(t *testing.T) {
	p, err := New(Dependencies{Hosts: noHosts{}, Checker: noChecker{}, Slots: 1, Capacity: 3})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(id string, urgent bool) bool {
		return p.RequestProbe(resource.ProbeRequest{Key: key(id), Urgent: urgent})
	}
	for _, id := range []string{"a", "a", "b", "c"} {
		if !ask(id, false) {
			t.Fatalf("%s refused", id)
		}
	}
	if ask("d", true) {
		t.Fatal("a full queue accepted another Host")
	}
	if first, again := ask("c", true), ask("c", true); !first || !again {
		t.Fatal("promoting a queued Host was refused")
	}
	var order []string
	for {
		next, ok := p.next()
		if !ok {
			break
		}
		order = append(order, string(next.ID))
		if next.ID == "c" {
			// Asked for while running: nothing new is queued until it ends.
			ask("c", false)
			ask("c", false)
			if _, waiting := p.waiting[next]; waiting {
				t.Fatal("a running Host was queued again")
			}
		}
	}
	if len(order) != 3 || order[0] != "c" || order[1] != "a" || order[2] != "b" {
		t.Fatalf("order = %v, want c a b", order)
	}
	p.done(key("c"))
	if next, ok := p.next(); !ok || next.ID != "c" {
		t.Fatalf("the Host asked for while running was not probed again: %v %v", next, ok)
	}
	p.done(key("c"))
	if _, ok := p.next(); ok {
		t.Fatal("one request while running led to more than one more probe")
	}
}

func TestSlotRange(t *testing.T) {
	for _, n := range []int{-1, 129} {
		if _, err := New(Dependencies{Hosts: noHosts{}, Checker: noChecker{}, Slots: n}); err == nil {
			t.Errorf("%d probe slots accepted", n)
		}
	}
}

// stopChecker counts checks; with hang set, a check lasts until its context ends.
type stopChecker struct {
	checked atomic.Int32
	hang    bool
}

func (c *stopChecker) ReconcileHost(ctx context.Context, _ *resource.Host) (resource.HostObservation, error) {
	if c.hang {
		<-ctx.Done()
		return resource.HostObservation{}, ctx.Err()
	}
	c.checked.Add(1)
	return resource.HostObservation{}, nil
}

type anyHost struct{}

func (anyHost) GetHost(context.Context, domain.WorkspaceID, resource.ID) (*resource.Host, error) {
	return &resource.Host{}, nil
}

type countingSink struct{ stored atomic.Int32 }

func (s *countingSink) ProbeFinished(ctx context.Context, _ *resource.Host, _ resource.HostObservation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.stored.Add(1)
	return nil
}

// A stop finishes the checks already asked for and stores their results: the
// events that asked for them are acknowledged, so dropping them would leave
// the Hosts unchecked until the next resync.
func TestStopDrainsQueuedChecks(t *testing.T) {
	checker, sink := &stopChecker{}, &countingSink{}
	p, err := New(Dependencies{Hosts: anyHost{}, Checker: checker, Slots: 2})
	if err != nil {
		t.Fatal(err)
	}
	p.SetSink(sink)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		p.RequestProbe(resource.ProbeRequest{Key: key(id)})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // stopping before any check has started
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if checker.checked.Load() != 5 || sink.stored.Load() != 5 {
		t.Fatalf("checked %d, stored %d, want 5 and 5", checker.checked.Load(), sink.stored.Load())
	}
}

// A check that does not finish is cancelled after the drain deadline, and
// nothing still waiting is started.
func TestStopBoundsTheDrain(t *testing.T) {
	sink := &countingSink{}
	p, err := New(Dependencies{Hosts: anyHost{}, Checker: &stopChecker{hang: true}, Slots: 1, DrainTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	p.SetSink(sink)
	for _, id := range []string{"a", "b"} {
		p.RequestProbe(resource.ProbeRequest{Key: key(id)})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- p.Start(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the drain was not bounded")
	}
	if _, waiting := p.waiting[key("b")]; !waiting || sink.stored.Load() != 0 {
		t.Fatalf("waiting = %v, stored = %d", p.waiting, sink.stored.Load())
	}
}

type grantedLeases struct{}

func (grantedLeases) AcquireResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	lease.Token = 1
	return lease, true, nil
}

func (grantedLeases) RenewResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	return lease, true, nil
}

func (grantedLeases) ReleaseResourceLease(context.Context, resource.Lease) error { return nil }

type fenceSink struct{ fence resource.LeaseFence }

func (s *fenceSink) ProbeFinished(ctx context.Context, _ *resource.Host, _ resource.HostObservation) error {
	s.fence, _ = resource.LeaseFenceFromContext(ctx)
	return nil
}

// A result is written under the prober's own lease: the fence names its owner.
func TestStoreFenceNamesItsOwner(t *testing.T) {
	p, err := New(Dependencies{Hosts: noHosts{}, Checker: noChecker{}, Leases: grantedLeases{}})
	if err != nil {
		t.Fatal(err)
	}
	sink := &fenceSink{}
	p.SetSink(sink)
	host := &resource.Host{Metadata: resource.HostMetadata{WorkspaceID: 1, ID: "h"}}
	if err := p.store(context.Background(), host, resource.HostObservation{}); err != nil {
		t.Fatal(err)
	}
	if want := (resource.LeaseFence{Kind: "host", WorkspaceID: 1, ID: "h", Owner: p.owner, Token: 1}); sink.fence != want {
		t.Fatalf("fence = %+v, want %+v", sink.fence, want)
	}
}
