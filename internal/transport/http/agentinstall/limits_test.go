package agentinstall_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/transport/http/agentinstall"
)

func TestNetwork(t *testing.T) {
	for ip, want := range map[string]string{
		"192.0.2.7":              "192.0.2.7",
		"::ffff:192.0.2.7":       "192.0.2.7",
		"2001:db8:1:2::3":        "2001:db8:1::/48",
		"2001:db8:1:ffff::3":     "2001:db8:1::/48",
		"2001:db8:2::3":          "2001:db8:2::/48",
		"fe80::1%eth0":           "fe80::/48",
		"no address, but a name": "no address, but a name",
	} {
		if got := agentinstall.Network(ip); got != want {
			t.Errorf("Network(%q) = %q, want %q", ip, got, want)
		}
	}
}

// enter waits until the gate holds the caller, as running or in the queue.
func enter(g *agentinstall.Gate, client string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := g.Enter(context.Background(), client)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	return done
}

func answer(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("no answer")
		return nil
	}
}

func waits(done <-chan error) bool { return len(done) == 0 }

func TestAFreePlaceGoesToTheNetworkWithTheFewest(t *testing.T) {
	gate := agentinstall.NewGate(agentinstall.Limits{AtOnce: 2, AtOnceFrom: 2, Waiting: 10, WaitingFrom: 5, Wait: time.Minute})
	leave, err := gate.Enter(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := answer(t, enter(gate, "a")); err != nil {
		t.Fatal(err)
	}
	if gate.Crowded() {
		t.Error("nobody waits yet")
	}
	early, late := enter(gate, "a"), enter(gate, "b")
	if !waits(early) || !waits(late) || !gate.Crowded() {
		t.Fatal("both have to wait")
	}
	leave()
	leave() // a second time frees nothing
	if err := answer(t, late); err != nil || !waits(early) {
		t.Errorf("the network without a download comes first: %v, the other waits: %v", err, waits(early))
	}
}

func TestAFullQueueMakesRoomForAnotherNetwork(t *testing.T) {
	gate := agentinstall.NewGate(agentinstall.Limits{AtOnce: 1, AtOnceFrom: 1, Waiting: 3, WaitingFrom: 3, Wait: time.Minute})
	if _, err := gate.Enter(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	first, second, third := enter(gate, "a"), enter(gate, "a"), enter(gate, "a")
	if err := answer(t, enter(gate, "a")); !errors.Is(err, agentinstall.ErrBusy) {
		t.Errorf("more than its own queue: %v", err)
	}
	honest := enter(gate, "b")
	if err := answer(t, third); !errors.Is(err, agentinstall.ErrBusy) || !waits(honest) || !waits(first) || !waits(second) {
		t.Errorf("the last one of the longest queue has to go: %v", err)
	}
	// Two and one: whoever has as many waiting takes no place of another.
	if err := answer(t, enter(gate, "b")); !errors.Is(err, agentinstall.ErrBusy) {
		t.Errorf("a queue of the same length: %v", err)
	}
}

// Many come, leave and give up at once; the limits hold and nothing is left.
func TestTheGateKeepsCount(t *testing.T) {
	limits := agentinstall.Limits{AtOnce: 8, AtOnceFrom: 3, Waiting: 20, WaitingFrom: 10, Wait: 5 * time.Millisecond}
	gate := agentinstall.NewGate(limits)
	var running, served atomic.Int64
	var all sync.WaitGroup
	for client := range 12 {
		for range 12 {
			all.Go(func() {
				for range 40 {
					ctx, cancel := context.WithTimeout(context.Background(), time.Duration(client+1)*time.Millisecond)
					leave, err := gate.Enter(ctx, fmt.Sprint(client))
					if err == nil {
						if now := running.Add(1); now > int64(limits.AtOnce) {
							t.Errorf("%d at once", now)
						}
						served.Add(1)
						time.Sleep(200 * time.Microsecond)
						running.Add(-1)
						leave()
					}
					cancel()
				}
			})
		}
	}
	all.Wait()
	if served.Load() == 0 || gate.Crowded() {
		t.Errorf("%d served, crowded %v", served.Load(), gate.Crowded())
	}
	// Every place is free again.
	for i := range limits.AtOnce {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if _, err := gate.Enter(ctx, fmt.Sprint("after ", i)); err != nil {
			t.Fatalf("place %d is lost: %v", i, err)
		}
		cancel()
	}
}
