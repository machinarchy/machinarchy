package ssh

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// sharedLeases is one lease as the database keeps it: held until it expires or
// is released. The renewals numbered up to failures are refused.
type sharedLeases struct {
	mu       sync.Mutex
	owner    string
	expires  time.Time
	failures int
	renewals int
}

func (s *sharedLeases) AcquireResourceLease(_ context.Context, lease resource.Lease, now time.Time, ttl time.Duration) (resource.Lease, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner != lease.Owner && now.Before(s.expires) {
		return lease, false, nil
	}
	s.owner, s.expires = lease.Owner, now.Add(ttl)
	return lease, true, nil
}

func (s *sharedLeases) RenewResourceLease(_ context.Context, lease resource.Lease, now time.Time, ttl time.Duration) (resource.Lease, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renewals++
	if s.renewals <= s.failures {
		return lease, false, errors.New("connection refused")
	}
	if s.owner != lease.Owner || !now.Before(s.expires) {
		return lease, false, nil
	}
	s.expires = now.Add(ttl)
	return lease, true, nil
}

func (s *sharedLeases) ReleaseResourceLease(context.Context, resource.Lease) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owner, s.expires = "", time.Time{}
	return nil
}

// slowHosts takes as long as a poll of a slow host.
type slowHosts struct {
	resource.HostRepository
	poll func(context.Context)
}

func (s slowHosts) GetHost(ctx context.Context, _ domain.WorkspaceID, _ resource.ID) (*resource.Host, error) {
	s.poll(ctx)
	return nil, errors.New("unused")
}

type noProfiles struct{ ProfileReader }

func (noProfiles) GetAccessProfileRevision(context.Context, domain.WorkspaceID, resource.ID, uint64) (*resource.AccessProfileRevision, error) {
	return nil, errors.New("unused")
}

func TestSlowPollKeepsItsHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		leases := &sharedLeases{failures: 1}
		ctx, stop := context.WithCancel(t.Context())
		host := hostKey{workspace: 1, host: "host"}
		takenOver := false
		hosts := slowHosts{poll: func(pollCtx context.Context) {
			for range 10 {
				time.Sleep(30 * time.Second)
				_, acquired, _ := leases.AcquireResourceLease(pollCtx, resource.Lease{Owner: "another"}, time.Now(), hostLeaseTTL)
				takenOver = takenOver || acquired
			}
			if pollCtx.Err() != nil {
				t.Error("the poll was stopped by one failed renewal")
			}
			stop() // the poll ends here
		}}
		sink := &core.Sink{Owner: "one", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: core.NewMetrics(nil)}
		p := &poller{a: &Adapter{deps: Dependencies{Hosts: hosts, Profiles: noProfiles{}, Leases: leases}, sink: sink,
			detached: &countedProgress{opened: map[resource.ID]int{}}}, now: time.Now}
		p.pollHost(ctx, host, []resource.DetachedTarget{{OperationID: "op", HostID: "host"}})
		if takenOver {
			t.Fatal("another poller took the host during the poll")
		}
	})
}
