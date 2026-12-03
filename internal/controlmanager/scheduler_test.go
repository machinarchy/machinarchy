package controlmanager

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type dueSchedules struct {
	keys  []resource.ScheduleKey
	fired []resource.ID
	fail  resource.ID
	err   error
	stop  context.CancelFunc
}

func (d *dueSchedules) ListDueSchedules(_ context.Context, _ time.Time, after resource.ID, limit int) ([]resource.ScheduleKey, error) {
	var out []resource.ScheduleKey
	for _, key := range d.keys {
		if key.ID > after && len(out) < limit {
			out = append(out, key)
		}
	}
	return out, d.err
}

func (d *dueSchedules) FireSchedule(_ context.Context, _ int, id resource.ID, _ time.Time) (*resource.ScheduleFiring, error) {
	d.fired = append(d.fired, id)
	if d.stop != nil {
		d.stop()
	}
	if id == d.fail {
		return nil, errors.New("storage is down")
	}
	return &resource.ScheduleFiring{Outcome: resource.FiringFired}, nil
}

func TestSchedulerSweep(t *testing.T) {
	keys := []resource.ScheduleKey{{WorkspaceID: 1, ID: "a"}, {WorkspaceID: 1, ID: "b"}, {WorkspaceID: 2, ID: "c"}}
	newScheduler := func(d *dueSchedules, leases resource.LeaseStore) *Scheduler {
		s, err := NewScheduler(SchedulerDependencies{Due: d, Firer: d, Leases: leases})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	// One schedule's failure does not stop the others.
	d := &dueSchedules{keys: keys, fail: "a"}
	if err := newScheduler(d, nil).Once(context.Background()); err == nil || !slices.Equal(d.fired, []resource.ID{"a", "b", "c"}) {
		t.Fatalf("fired %v, %v", d.fired, err)
	}

	// Another replica holds the lease: nothing is read or fired.
	d = &dueSchedules{keys: keys}
	if err := newScheduler(d, &otherHolds{}).Once(context.Background()); err != nil || len(d.fired) != 0 {
		t.Fatalf("without the lease fired %v, %v", d.fired, err)
	}

	// Cancellation stops between schedules.
	ctx, cancel := context.WithCancel(context.Background())
	d = &dueSchedules{keys: keys, stop: cancel}
	if err := newScheduler(d, nil).Once(ctx); !errors.Is(err, context.Canceled) || len(d.fired) != 1 {
		t.Fatalf("after cancel fired %v, %v", d.fired, err)
	}
	if err := newScheduler(d, nil).Start(ctx); err != nil {
		t.Fatalf("Start on a cancelled context = %v", err)
	}
}

// otherHolds is a lease another replica holds.
type otherHolds struct{ resource.LeaseStore }

func (otherHolds) AcquireResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	return lease, false, nil
}
