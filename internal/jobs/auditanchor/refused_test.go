package job

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/cli/anchorcheck"
	"github.com/machinarchy/machinarchy/internal/domain"
)

func counted(t *testing.T, registry prometheus.Gatherer, name string) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() == name {
			return family.GetMetric()[0].GetCounter().GetValue()
		}
	}
	return -1
}

// A refusal that asking again cannot change waits for the longest pause at
// once; everything else is tried again soon.
func TestARefusalWaitsForTheLongestPause(t *testing.T) {
	for _, tc := range []struct {
		status  int
		refused bool
	}{
		{http.StatusBadRequest, true},
		{http.StatusUnauthorized, true},
		{http.StatusNotFound, true},
		{http.StatusRequestEntityTooLarge, true},
		{http.StatusRequestTimeout, false},
		{http.StatusTooManyRequests, false},
		{http.StatusServiceUnavailable, false},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			first, second := make(chan struct{}), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				switch requests.Add(1) {
				case 1:
					close(first)
				case 2:
					close(second)
				}
			}))
			defer server.Close()
			store := &fakeStore{heads: []auditanchor.Head{{WorkspaceID: 1, EventID: 3, Hash: "h3", Events: 3}}, last: map[domain.WorkspaceID]*auditanchor.Last{}}
			registry := prometheus.NewRegistry()
			a, err := New(store, auditanchor.NewHTTPSink(server.URL, "token"), 20*time.Millisecond, registry, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- a.Start(ctx) }()
			defer cancel()

			<-first
			if tc.refused {
				select {
				case <-second:
					t.Error("a refusal was tried again soon")
				case <-time.After(500 * time.Millisecond):
				}
			} else {
				select {
				case <-second:
				case <-time.After(10 * time.Second):
					t.Error("not tried again")
				}
			}
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
			if got := counted(t, registry, "machinarchy_audit_anchor_failures_total"); got < 1 {
				t.Errorf("failures = %v, want at least 1", got)
			}
			if got, want := counted(t, registry, "machinarchy_audit_anchor_refused_total"), map[bool]float64{true: 1}[tc.refused]; got != want {
				t.Errorf("refused = %v, want %v", got, want)
			}
		})
	}
}

// A sink that stores an anchor and does not answer gets a second one for the
// same head, with a later time and so another hash. ADR-063 calls such copies
// harmless: the check of the sink's records accepts both, and what follows.
func TestACopyInTheSinkStillVerifies(t *testing.T) {
	a, store, sink, now := setup(t)
	var records []anchorcheck.Record
	lost := true
	a.sink = sinkFunc(func(r auditanchor.Record) error {
		records = append(records, anchorcheck.Record{WorkspaceID: int(r.WorkspaceID), EventID: r.EventID, Hash: r.Hash, Events: r.Events,
			CheckpointHash: r.CheckpointHash, CreatedAt: r.CreatedAt, PrevAnchorHash: r.PrevAnchorHash, AnchorHash: r.AnchorHash})
		if lost {
			return errors.New("no answer")
		}
		return sink.Write(context.Background(), r)
	})
	if err := a.Once(context.Background()); err == nil {
		t.Fatal("a lost answer must be reported")
	}
	lost = false
	*now = now.Add(time.Minute)
	if err := a.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	store.heads[0].EventID, store.heads[0].Hash = 4, "h4"
	*now = now.Add(time.Hour)
	if err := a.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 || records[0].EventID != records[1].EventID || records[0].AnchorHash == records[1].AnchorHash {
		t.Fatalf("records = %+v, want two for one head and one after it", records)
	}
	result := anchorcheck.Verify(1, records, anchorcheck.Chain{Hashes: map[int64]string{3: "h3", 4: "h4"}, Head: 4})
	if !result.OK() || result.Checked != 3 {
		t.Errorf("the sink's records do not verify: %+v", result)
	}
}
