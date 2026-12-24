package workretention

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type call struct {
	kind   resource.WorkKind
	cutoff time.Time
	after  string
}

// shelf holds a number of batches of each kind.
type shelf struct {
	batches map[resource.WorkKind]int
	fail    map[resource.WorkKind]error
	calls   []call
	sources []string
	during  func()
}

func (s *shelf) DeleteFinishedWork(ctx context.Context, kind resource.WorkKind, cutoff time.Time, after resource.WorkCursor, _ int) (resource.WorkDeletion, error) {
	actor, _ := domain.AuditActorFrom(ctx)
	s.sources = append(s.sources, actor.Source)
	s.calls = append(s.calls, call{kind, cutoff, after.ID})
	if s.during != nil {
		s.during()
	}
	if err := s.fail[kind]; err != nil {
		return resource.WorkDeletion{Next: after}, err
	}
	if s.batches[kind] == 0 {
		return resource.WorkDeletion{Next: after, Done: true}, nil
	}
	s.batches[kind]--
	return resource.WorkDeletion{Next: resource.WorkCursor{ID: fmt.Sprintf("%s-%d", kind, s.batches[kind])}, Operations: 2, Plans: 1}, nil
}

func (s *shelf) kinds() []resource.WorkKind {
	var kinds []resource.WorkKind
	for _, c := range s.calls {
		kinds = append(kinds, c.kind)
	}
	return kinds
}

type leases struct {
	held, lost bool
	log        []string
}

func (l *leases) AcquireResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	l.log = append(l.log, "acquire")
	return lease, !l.held, nil
}

func (l *leases) RenewResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	l.log = append(l.log, "renew")
	return lease, !l.lost, nil
}

func (l *leases) ReleaseResourceLease(context.Context, resource.Lease) error {
	l.log = append(l.log, "release")
	return nil
}

func newTestSweeper(t *testing.T, s *shelf, l resource.LeaseStore, ages Ages) (*Sweeper, *time.Time) {
	t.Helper()
	sweeper, err := New(s, l, ages, prometheus.NewRegistry(), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	sweeper.now = func() time.Time { return now }
	sweeper.times.pause = 0
	return sweeper, &now
}

func counted(t *testing.T, counter prometheus.Metric) float64 {
	t.Helper()
	var metric dto.Metric
	if err := counter.Write(&metric); err != nil {
		t.Fatal(err)
	}
	return metric.GetCounter().GetValue()
}

var allAges = Ages{QuietChecks: 24 * time.Hour, Runs: 48 * time.Hour, Changes: 72 * time.Hour}

func TestEachKindHasItsAge(t *testing.T) {
	s := &shelf{batches: map[resource.WorkKind]int{resource.WorkRuns: 1}}
	sweeper, now := newTestSweeper(t, s, nil, allAges)
	if err := sweeper.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []call{{resource.WorkWorkflowRuns, now.Add(-72 * time.Hour), ""}, {resource.WorkPlans, now.Add(-72 * time.Hour), ""},
		{resource.WorkPlanHistory, now.Add(-72 * time.Hour), ""}, {resource.WorkQuietChecks, now.Add(-24 * time.Hour), ""},
		{resource.WorkRuns, now.Add(-48 * time.Hour), ""}, {resource.WorkRuns, now.Add(-48 * time.Hour), "runs-0"}}
	if !slices.Equal(s.calls, want) {
		t.Fatalf("calls = %v\nwant %v", s.calls, want)
	}
	if slices.ContainsFunc(s.sources, func(source string) bool { return source != AuditSource }) {
		t.Fatalf("actors = %v", s.sources)
	}
	if runs, plans := counted(t, sweeper.deleted.WithLabelValues("run")), counted(t, sweeper.deleted.WithLabelValues("plan")); runs != 2 || plans != 1 {
		t.Fatalf("counted %v runs and %v plans", runs, plans)
	}
}

func TestAnAgeOfZeroKeepsForEver(t *testing.T) {
	for _, tc := range []struct {
		ages Ages
		want []resource.WorkKind
	}{
		{Ages{QuietChecks: time.Hour}, []resource.WorkKind{resource.WorkQuietChecks}},
		{Ages{Runs: time.Hour}, []resource.WorkKind{resource.WorkRuns}},
		{Ages{Changes: time.Hour}, []resource.WorkKind{resource.WorkWorkflowRuns, resource.WorkPlans, resource.WorkPlanHistory}},
	} {
		s := &shelf{}
		sweeper, _ := newTestSweeper(t, s, nil, tc.ages)
		if err := sweeper.Once(context.Background()); err != nil || !slices.Equal(s.kinds(), tc.want) {
			t.Errorf("%+v asks for %v, %v; want %v", tc.ages, s.kinds(), err, tc.want)
		}
	}
	for _, ages := range []Ages{{}, {Runs: -time.Hour}, {Runs: time.Hour, Changes: -1}} {
		if _, err := New(&shelf{}, nil, ages, nil, nil); err == nil {
			t.Errorf("%+v was accepted", ages)
		}
	}
}

// A pass goes on where the last one stopped, and once a day looks at
// everything old again.
func TestPassesGoOn(t *testing.T) {
	s := &shelf{batches: map[resource.WorkKind]int{resource.WorkRuns: 3}}
	sweeper, now := newTestSweeper(t, s, nil, Ages{Runs: time.Hour})
	// Each batch takes three minutes: a pass of five holds two.
	s.during = func() { *now = now.Add(3 * time.Minute) }
	after := func() (ids []string) {
		s.calls = nil
		if err := sweeper.Once(context.Background()); err != nil {
			t.Fatal(err)
		}
		for _, c := range s.calls {
			ids = append(ids, c.after)
		}
		return ids
	}
	if got := after(); !slices.Equal(got, []string{"", "runs-2"}) {
		t.Fatalf("first pass = %q", got)
	}
	if got := after(); !slices.Equal(got, []string{"runs-1", "runs-0"}) {
		t.Fatalf("second pass = %q", got)
	}
	*now = now.Add(time.Hour)
	if got := after(); !slices.Equal(got, []string{"runs-0"}) {
		t.Fatalf("a later pass = %q", got)
	}
	*now = now.Add(24 * time.Hour)
	if got := after(); !slices.Equal(got, []string{""}) {
		t.Fatalf("a pass a day later = %q", got)
	}
}

func TestAFailedKindDoesNotStopTheOthers(t *testing.T) {
	broken := errors.New("broken")
	s := &shelf{fail: map[resource.WorkKind]error{resource.WorkPlans: broken}}
	sweeper, _ := newTestSweeper(t, s, nil, allAges)
	if err := sweeper.Once(context.Background()); !errors.Is(err, broken) {
		t.Fatalf("pass = %v", err)
	}
	if got := s.kinds(); len(got) != 5 {
		t.Fatalf("kinds = %v", got)
	}
}

func TestOneServerSweeps(t *testing.T) {
	s, l := &shelf{batches: map[resource.WorkKind]int{resource.WorkRuns: 1}}, &leases{held: true}
	sweeper, _ := newTestSweeper(t, s, l, Ages{Runs: time.Hour})
	if err := sweeper.Once(context.Background()); err != nil || len(s.calls) != 0 {
		t.Fatalf("while another server sweeps = %v, %v", s.calls, err)
	}
	l.held, l.log = false, nil
	if err := sweeper.Once(context.Background()); err != nil || !slices.Equal(l.log, []string{"acquire", "renew", "renew", "release"}) {
		t.Fatalf("lease = %v, %v", l.log, err)
	}
	s.calls, l.lost, l.log = nil, true, nil
	if err := sweeper.Once(context.Background()); err == nil || len(s.calls) != 0 || l.log[len(l.log)-1] != "release" {
		t.Fatalf("with a lost lease = %v, %v, %v", s.calls, l.log, err)
	}
}

func TestStartStopsWithItsContext(t *testing.T) {
	s := &shelf{fail: map[resource.WorkKind]error{resource.WorkRuns: errors.New("broken")}}
	sweeper, _ := newTestSweeper(t, s, nil, Ages{Runs: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	sweeper.times.first, sweeper.times.every = 0, 0
	s.during = func() {
		if len(s.calls) == 3 {
			cancel()
		}
	}
	if err := sweeper.Start(ctx); err != nil || len(s.calls) != 3 {
		t.Fatalf("start = %v after %d calls", err, len(s.calls))
	}
	if got := counted(t, sweeper.failures); got != 2 {
		t.Fatalf("failures = %v", got)
	}
}
