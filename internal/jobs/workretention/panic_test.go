package workretention

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

func TestAPanicDoesNotEndTheJob(t *testing.T) {
	jobtest.SurvivesPanic(t, "work-retention", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		s, err := New(&shelf{during: work}, nil, Ages{Runs: time.Hour}, registerer, logger)
		if err != nil {
			t.Fatal(err)
		}
		s.times.first, s.times.every = 0, jobtest.Every
		return s.Start
	})
}

// A kind of work that panics gives the lease back and leaves the other kinds
// their turn, as one that fails does.
func TestAPanicReleasesTheLeaseAndLeavesTheOtherKindsTheirTurn(t *testing.T) {
	s, l := &shelf{}, &leases{}
	s.during = func() {
		if len(s.calls) == 1 {
			panic("boom")
		}
	}
	sweeper, _ := newTestSweeper(t, s, l, allAges)
	if err := sweeper.Once(context.Background()); err == nil {
		t.Error("a panic must be reported")
	}
	if want := []resource.WorkKind{resource.WorkWorkflowRuns, resource.WorkPlans, resource.WorkPlanHistory, resource.WorkQuietChecks, resource.WorkRuns}; !slices.Equal(s.kinds(), want) {
		t.Errorf("kinds = %v, want %v", s.kinds(), want)
	}
	if last := l.log[len(l.log)-1]; last != "release" {
		t.Errorf("leases = %v, want the lease released at the end", l.log)
	}
}
