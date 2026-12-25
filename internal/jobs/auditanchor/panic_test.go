package job

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

type sinkFunc func(auditanchor.Record) error

func (f sinkFunc) Write(_ context.Context, r auditanchor.Record) error { return f(r) }

type headsFunc struct {
	fakeStore
	work func()
}

func (h *headsFunc) AuditHeads(context.Context) ([]auditanchor.Head, error) {
	h.work()
	return nil, nil
}

func TestAPanicDoesNotEndTheJob(t *testing.T) {
	jobtest.SurvivesPanic(t, "audit-anchor", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		a, err := New(&headsFunc{work: work}, &fakeSink{}, jobtest.Every, registerer, logger)
		if err != nil {
			t.Fatal(err)
		}
		return a.Start
	})
}

// A workspace whose anchor panics keeps the lag growing, as one that fails
// does, and leaves the others their anchors.
func TestAPanicRaisesTheLagAndLeavesTheOtherWorkspacesTheirAnchors(t *testing.T) {
	a, store, sink, now := setup(t)
	store.heads = append(store.heads, auditanchor.Head{WorkspaceID: 2, EventID: 5, Hash: "h5", Events: 1})
	a.sink = sinkFunc(func(r auditanchor.Record) error {
		if r.WorkspaceID == 1 {
			panic("boom")
		}
		return sink.Write(context.Background(), r)
	})
	if err := a.Once(context.Background()); err == nil {
		t.Error("a panic must be reported")
	}
	if len(sink.got) != 1 || sink.got[0].WorkspaceID != domain.WorkspaceID(2) {
		t.Errorf("anchored %+v, want workspace 2", sink.got)
	}
	*now = now.Add(20 * time.Minute)
	_ = a.Once(context.Background())
	if a.lag < 19*60 {
		t.Errorf("lag = %v seconds, want about 1200", a.lag)
	}
}
