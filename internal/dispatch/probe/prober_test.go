package probe

import (
	"context"
	"testing"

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
