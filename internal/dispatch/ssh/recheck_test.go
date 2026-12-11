package ssh

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
)

type countingRechecker struct{ calls []resource.ID }

func (c *countingRechecker) RequestHostRecheck(_ context.Context, _ domain.WorkspaceID, id resource.ID, _ string) error {
	c.calls = append(c.calls, id)
	return nil
}

// A bulk run against a rekeyed host queues one recheck, not one per target;
// other errors never do; each Host has its own interval.
func TestHostRecheckIsThrottledPerHost(t *testing.T) {
	rechecker := &countingRechecker{}
	w := &Adapter{deps: Dependencies{HostRechecker: rechecker}, sink: &core.Sink{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	first, _ := resource.NewResourceID()
	second, _ := resource.NewResourceID()
	for range 5 {
		w.recheckAfterHostKeyFailure(context.Background(), 1, first, hostaccess.ErrHostKey)
	}
	w.recheckAfterHostKeyFailure(context.Background(), 1, second, fmt.Errorf("wrapped: %w", hostaccess.ErrHostKey))
	w.recheckAfterHostKeyFailure(context.Background(), 1, second, hostaccess.ErrAuth)
	if len(rechecker.calls) != 2 || rechecker.calls[0] != first || rechecker.calls[1] != second {
		t.Fatalf("rechecks = %v, want one for each of the two Hosts", rechecker.calls)
	}
	w.rechecked[first] = time.Now().Add(-2 * recheckInterval)
	w.recheckAfterHostKeyFailure(context.Background(), 1, first, hostaccess.ErrHostKey)
	if len(rechecker.calls) != 3 {
		t.Fatalf("after the interval: %v, want a third recheck", rechecker.calls)
	}
}
