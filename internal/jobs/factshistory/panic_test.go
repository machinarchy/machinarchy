package factshistory

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

type historyFunc struct {
	resource.HostFactsHistoryRepository
	work func()
}

func (h historyFunc) PruneHostFactsHistory(context.Context, time.Time, int) (int64, error) {
	h.work()
	return 0, nil
}

func TestAPanicDoesNotEndTheJob(t *testing.T) {
	jobtest.SurvivesPanic(t, "facts-history", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		s, err := New(historyFunc{work: work}, time.Hour, registerer, logger)
		if err != nil {
			t.Fatal(err)
		}
		s.every = jobtest.Every
		return s.Start
	})
}
