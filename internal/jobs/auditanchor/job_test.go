package job

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/domain"
)

type fakeStore struct {
	heads []auditanchor.Head
	last  map[domain.WorkspaceID]*auditanchor.Last
	saved []auditanchor.Record
	err   error
	// saveErr fails SaveAnchor.
	saveErr error
}

func (f *fakeStore) AuditHeads(context.Context) ([]auditanchor.Head, error) { return f.heads, f.err }
func (f *fakeStore) LastAnchor(_ context.Context, ws domain.WorkspaceID) (*auditanchor.Last, error) {
	return f.last[ws], f.err
}
func (f *fakeStore) SaveAnchor(_ context.Context, r auditanchor.Record, at time.Time) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = append(f.saved, r)
	f.last[r.WorkspaceID] = &auditanchor.Last{EventID: r.EventID, Hash: r.Hash, CheckpointHash: r.CheckpointHash, AnchorHash: r.AnchorHash, AnchoredAt: at}
	return nil
}

type fakeSink struct {
	got  []auditanchor.Record
	fail error
}

func (f *fakeSink) Write(_ context.Context, r auditanchor.Record) error {
	if f.fail != nil {
		return f.fail
	}
	f.got = append(f.got, r)
	return nil
}

func setup(t *testing.T) (*Anchorer, *fakeStore, *fakeSink, *time.Time) {
	t.Helper()
	store := &fakeStore{heads: []auditanchor.Head{{WorkspaceID: 1, EventID: 3, Hash: "h3", Events: 3}}, last: map[domain.WorkspaceID]*auditanchor.Last{}}
	sink := &fakeSink{}
	a, err := New(store, sink, 5*time.Minute, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(10_000, 0)
	a.now = func() time.Time { return now }
	return a, store, sink, &now
}

func TestOnceAnchorsChangedHeadsAtMostOncePerInterval(t *testing.T) {
	a, store, sink, now := setup(t)
	ctx := context.Background()
	if err := a.Once(ctx); err != nil || len(sink.got) != 1 || sink.got[0].EventID != 3 || sink.got[0].PrevAnchorHash != "" {
		t.Fatalf("first anchor: %+v, %v", sink.got, err)
	}
	_ = a.Once(ctx) // unchanged head: nothing new
	store.heads[0].EventID, store.heads[0].Hash = 4, "h4"
	*now = now.Add(time.Minute)
	_ = a.Once(ctx) // changed, but inside the interval
	if len(sink.got) != 1 {
		t.Fatalf("anchored inside the interval: %+v", sink.got)
	}
	*now = now.Add(5 * time.Minute)
	if err := a.Once(ctx); err != nil || len(sink.got) != 2 || sink.got[1].EventID != 4 || sink.got[1].PrevAnchorHash != sink.got[0].AnchorHash {
		t.Fatalf("second anchor must chain to the first: %+v, %v", sink.got, err)
	}
}

func TestOnceAnchorsAtOnceAfterAPrune(t *testing.T) {
	a, store, sink, now := setup(t)
	_ = a.Once(context.Background())
	store.heads[0] = auditanchor.Head{WorkspaceID: 1, EventID: 9, Hash: "h9", Events: 5, CheckpointHash: "cp"}
	*now = now.Add(time.Second)
	if err := a.Once(context.Background()); err != nil || len(sink.got) != 2 || sink.got[1].CheckpointHash != "cp" {
		t.Fatalf("a new checkpoint must be anchored inside the interval: %+v, %v", sink.got, err)
	}
}

func TestSinkFailureSavesNothingAndIsRetried(t *testing.T) {
	a, store, sink, now := setup(t)
	sink.fail = errors.New("down")
	if err := a.Once(context.Background()); err == nil {
		t.Fatal("a failing sink must be reported")
	}
	if len(store.saved) != 0 {
		t.Fatal("an unacknowledged anchor was saved as sent")
	}
	sink.fail = nil
	*now = now.Add(time.Second)
	if err := a.Once(context.Background()); err != nil || len(sink.got) != 1 || len(store.saved) != 1 {
		t.Fatalf("retry = %+v, %v", sink.got, err)
	}
}

func TestLagGaugeShowsAnOverdueUnacknowledgedHead(t *testing.T) {
	a, store, sink, now := setup(t)
	_ = a.Once(context.Background())
	store.heads[0].EventID, store.heads[0].Hash = 4, "h4"
	sink.fail = errors.New("down")
	*now = now.Add(20 * time.Minute)
	_ = a.Once(context.Background())
	if a.lag < 19*60 {
		t.Errorf("lag = %v seconds, want about 1200", a.lag)
	}
}

func TestGuardRefusesOnlyWhenTheAnchorIsStale(t *testing.T) {
	store := &fakeStore{heads: []auditanchor.Head{{WorkspaceID: 1, EventID: 3, Hash: "h3"}}, last: map[domain.WorkspaceID]*auditanchor.Last{}}
	now := time.Unix(10_000, 0)
	g := Guard{Store: store, Interval: time.Minute, Now: func() time.Time { return now }}
	if err := g.CheckAnchorFresh(context.Background(), 1); !errors.Is(err, domain.ErrAuditAnchorStale) {
		t.Fatalf("never anchored: %v, want stale", err)
	}
	store.last[1] = &auditanchor.Last{EventID: 2, Hash: "h2", AnchoredAt: now.Add(-90 * time.Second)}
	if err := g.CheckAnchorFresh(context.Background(), 1); err != nil {
		t.Fatalf("recent anchor: %v, want fresh", err)
	}
	store.last[1].AnchoredAt = now.Add(-3 * time.Minute)
	if err := g.CheckAnchorFresh(context.Background(), 1); !errors.Is(err, domain.ErrAuditAnchorStale) {
		t.Fatalf("old anchor: %v, want stale", err)
	}
	store.last[1] = &auditanchor.Last{EventID: 3, Hash: "h3", AnchoredAt: now.Add(-24 * time.Hour)}
	if err := g.CheckAnchorFresh(context.Background(), 1); err != nil {
		t.Fatalf("head already anchored: %v, want fresh however old", err)
	}
}

func TestNewRejectsMissingParts(t *testing.T) {
	if _, err := New(nil, &fakeSink{}, time.Minute, nil, nil); err == nil {
		t.Error("a nil store must be rejected")
	}
	if _, err := New(&fakeStore{}, &fakeSink{}, 0, nil, nil); err == nil {
		t.Error("a zero interval must be rejected")
	}
}

// A sink that never worked has no anchor to count from: the lag counts from the
// oldest event, so it is not 0 while nothing has ever been acknowledged.
func TestLagCountsFromTheOldestEventWhenNothingWasEverAnchored(t *testing.T) {
	a, store, sink, now := setup(t)
	store.heads[0].FirstEventAt = now.Add(-20 * time.Minute)
	sink.fail = errors.New("down")
	_ = a.Once(context.Background())
	if a.lag < 19*60 {
		t.Errorf("lag = %v seconds, want about 1200", a.lag)
	}
}

func TestLagGrowsWhenSavingTheAnchorFails(t *testing.T) {
	a, store, _, now := setup(t)
	store.heads[0].FirstEventAt = now.Add(-20 * time.Minute)
	store.saveErr = errors.New("database is read-only")
	if err := a.Once(context.Background()); err == nil {
		t.Fatal("a failing save must be reported")
	}
	if a.lag < 19*60 {
		t.Errorf("lag = %v seconds, want about 1200", a.lag)
	}
}

func TestLagGrowsWhileTheStoreCannotBeRead(t *testing.T) {
	a, store, _, now := setup(t)
	store.err = errors.New("database is down")
	if err := a.Once(context.Background()); err == nil {
		t.Fatal("a failing read must be reported")
	}
	*now = now.Add(20 * time.Minute)
	_ = a.Once(context.Background())
	if a.lag < 19*60 {
		t.Errorf("lag = %v seconds, want about 1200", a.lag)
	}
	store.err = nil
	*now = now.Add(time.Second)
	if err := a.Once(context.Background()); err != nil || a.lag != 0 {
		t.Fatalf("after recovery: lag = %v, err = %v; want 0", a.lag, err)
	}
}
