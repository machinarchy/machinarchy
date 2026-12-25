package sessionprune

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

type prunerFunc func()

func (f prunerFunc) PruneSessions(context.Context, time.Time, int) (int, error) {
	f()
	return 0, nil
}

func (f prunerFunc) PruneLoginFailures(context.Context, time.Time, int) (int, error) {
	return 0, nil
}

func (f prunerFunc) RemovePrunedAuditEvents(context.Context, int) (int, error) {
	return 0, nil
}

func (f prunerFunc) PruneAPITokens(context.Context, time.Time, int) (int, error) {
	return 0, nil
}

func (f prunerFunc) PruneEnrollmentTokens(context.Context, time.Time, int) (int, error) {
	return 0, nil
}

func TestAPanicDoesNotEndTheJob(t *testing.T) {
	jobtest.SurvivesPanic(t, "session-prune", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		s, err := New(Stores{prunerFunc(work), prunerFunc(work), prunerFunc(work), prunerFunc(work), prunerFunc(work)}, registerer, logger)
		if err != nil {
			t.Fatal(err)
		}
		s.every = jobtest.Every
		return s.Start
	})
}
