package controlmanager

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type fakeJoinTokens struct {
	pages [][]resource.JoinToken
	err   error
}

func (f fakeJoinTokens) ListJoinTokens(_ context.Context, _ domain.WorkspaceID, cursor string, _ int) ([]resource.JoinToken, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	if cursor == "" && len(f.pages) > 1 {
		return f.pages[0], "next", nil
	}
	return f.pages[len(f.pages)-1], "", nil
}

func joinSeries(t *testing.T, c prometheus.Collector) map[string]float64 {
	t.Helper()
	registry := prometheus.NewRegistry()
	registry.MustRegister(c)
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			key := family.GetName()
			for _, label := range metric.GetLabel() {
				key += "/" + label.GetValue()
			}
			got[key] = metric.GetGauge().GetValue()
		}
	}
	return got
}

func TestJoinTokenCollector(t *testing.T) {
	now := time.Now()
	ends := resource.JoinToken{JoinTokenSpec: resource.JoinTokenSpec{MaxHosts: 1}, ExpiresAt: now.Add(time.Hour)}
	full := ends
	full.Hosts, full.ExpiresAt = 1, now.Add(30*24*time.Hour)
	store := fakeJoinTokens{pages: [][]resource.JoinToken{{ends}, {full}}}
	got := joinSeries(t, NewJoinTokenCollector(store, slog.New(slog.DiscardHandler)))
	for reason, want := range map[string]float64{"ends_soon": 1, "full": 1, "refused": 0} {
		if value, ok := got["machinarchy_join_tokens_needing_attention/"+reason]; !ok || value != want {
			t.Errorf("%s = %v (%v), want %v", reason, value, ok, want)
		}
	}
	// A failed read reports nothing rather than zero.
	if got := joinSeries(t, NewJoinTokenCollector(fakeJoinTokens{err: errors.New("down")}, slog.New(slog.DiscardHandler))); len(got) != 0 {
		t.Errorf("after a failed read = %v", got)
	}
}
