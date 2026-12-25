package outputretention

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

type expirerFunc func()

func (f expirerFunc) ExpireOperationOutput(context.Context, time.Time, int) (resource.OutputExpiry, error) {
	f()
	return resource.OutputExpiry{}, nil
}

func TestAPanicDoesNotEndTheJob(t *testing.T) {
	jobtest.SurvivesPanic(t, "output-retention", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		s, err := New(expirerFunc(work), time.Hour, registerer, logger)
		if err != nil {
			t.Fatal(err)
		}
		s.every = jobtest.Every
		return s.Start
	})
}
