package controlmanager

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// flakyLeases refuses the renewals numbered from 1 to failures.
type flakyLeases struct {
	mu       sync.Mutex
	failures int
	renewals int
}

func (f *flakyLeases) AcquireResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	lease.Token = 1
	return lease, true, nil
}

func (f *flakyLeases) RenewResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renewals++
	if f.renewals <= f.failures {
		return lease, false, errors.New("connection refused")
	}
	return lease, true, nil
}

func (f *flakyLeases) ReleaseResourceLease(context.Context, resource.Lease) error { return nil }

func TestReconcileKeepsItsLeaseThroughAFailedRenewal(t *testing.T) {
	const ttl = 1200 * time.Millisecond
	for name, test := range map[string]struct {
		failures int
		lost     bool
	}{"one failure": {failures: 1}, "database away": {failures: 1000, lost: true}} {
		t.Run(name, func(t *testing.T) {
			engine := newTestEngine(t, &fakeHostKeys{}, &fakeOutbox{}, 1)
			engine.cfg.ResourceLeaseTTL = ttl
			engine.deps.Leases = &flakyLeases{failures: test.failures}
			registration := engine.controllers[HostResourceKind]
			registration.cfg.StepTimeout = time.Minute
			var worked time.Duration
			registration.controller = controllerFunc{name: "slow", kind: HostResourceKind,
				run: func(ctx context.Context, _ ResourceKey) (ReconcileResult, error) {
					began := time.Now()
					select {
					case <-ctx.Done():
					case <-time.After(2 * ttl):
					}
					worked = time.Since(began)
					return ReconcileResult{}, ctx.Err()
				}}
			id, _ := resource.NewResourceID()
			_, err := engine.reconcile(context.Background(), registration, ResourceKey{Kind: HostResourceKind, WorkspaceID: 1, ID: string(id)}, func() {})
			switch {
			case !test.lost && err != nil:
				t.Fatalf("reconcile = %v, want it to keep its lease", err)
			case test.lost && (err == nil || worked >= ttl):
				t.Fatalf("reconcile = %v after %s, want it stopped before the lease (%s) ended", err, worked, ttl)
			}
		})
	}
}

// A step writes under its own lease: its fence names the engine as the owner.
func TestReconcileFenceNamesItsOwner(t *testing.T) {
	engine := newTestEngine(t, &fakeHostKeys{}, &fakeOutbox{}, 1)
	engine.deps.Leases = &flakyLeases{}
	registration := engine.controllers[HostResourceKind]
	var fence resource.LeaseFence
	registration.controller = controllerFunc{name: "host", kind: HostResourceKind,
		run: func(ctx context.Context, _ ResourceKey) (ReconcileResult, error) {
			fence, _ = resource.LeaseFenceFromContext(ctx)
			return ReconcileResult{}, nil
		}}
	if _, err := engine.reconcile(context.Background(), registration, ResourceKey{Kind: HostResourceKind, WorkspaceID: 1, ID: "h"}, func() {}); err != nil {
		t.Fatal(err)
	}
	if want := (resource.LeaseFence{Kind: "host", WorkspaceID: 1, ID: "h", Owner: engine.ownerID, Token: 1}); fence != want {
		t.Fatalf("fence = %+v, want %+v", fence, want)
	}
}
