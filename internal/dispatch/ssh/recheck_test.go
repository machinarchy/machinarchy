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
// each Host has its own interval.
func TestHostRecheckIsThrottledPerHost(t *testing.T) {
	rechecker := &countingRechecker{}
	w := &Adapter{deps: Dependencies{HostRechecker: rechecker}, sink: &core.Sink{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	first, _ := resource.NewResourceID()
	second, _ := resource.NewResourceID()
	for range 5 {
		w.recheckAfterConnectionFailure(context.Background(), 1, first, hostaccess.ErrHostKey)
	}
	w.recheckAfterConnectionFailure(context.Background(), 1, second, fmt.Errorf("wrapped: %w", hostaccess.ErrHostKey))
	w.recheckAfterConnectionFailure(context.Background(), 1, second, hostaccess.ErrAuth)
	if len(rechecker.calls) != 2 || rechecker.calls[0] != first || rechecker.calls[1] != second {
		t.Fatalf("rechecks = %v, want one for each of the two Hosts", rechecker.calls)
	}
	w.rechecked[first] = time.Now().Add(-2 * recheckInterval)
	w.recheckAfterConnectionFailure(context.Background(), 1, first, hostaccess.ErrHostKey)
	if len(rechecker.calls) != 3 {
		t.Fatalf("after the interval: %v, want a third recheck", rechecker.calls)
	}
}

// Entries older than the interval are dropped, so the map does not keep every
// Host that ever failed.
func TestHostRecheckForgetsExpiredHosts(t *testing.T) {
	rechecker := &countingRechecker{}
	w := &Adapter{deps: Dependencies{HostRechecker: rechecker}, sink: &core.Sink{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	expired, _ := resource.NewResourceID()
	recent, _ := resource.NewResourceID()
	next, _ := resource.NewResourceID()
	w.rechecked = map[resource.ID]time.Time{
		expired: time.Now().Add(-2 * recheckInterval),
		recent:  time.Now(),
	}
	w.recheckAfterConnectionFailure(context.Background(), 1, next, hostaccess.ErrHostKey)
	if _, ok := w.rechecked[expired]; ok {
		t.Fatal("the expired entry was kept")
	}
	if len(w.rechecked) != 2 {
		t.Fatalf("entries = %d, want the recent and the new Host", len(w.rechecked))
	}
	w.recheckAfterConnectionFailure(context.Background(), 1, recent, hostaccess.ErrHostKey)
	if len(rechecker.calls) != 1 || rechecker.calls[0] != next {
		t.Fatalf("rechecks = %v, want only the new Host: the recent one is still throttled", rechecker.calls)
	}
}

// Only a failure to connect says something about the Host; our own limits, a
// cancel or a refused target do not.
func TestOnlyConnectionFailuresAskForARecheck(t *testing.T) {
	for err, want := range map[error]string{
		hostaccess.ErrHostKey:       "host-key-rejected",
		hostaccess.ErrAuth:          "connection-failed",
		hostaccess.ErrRefused:       "connection-failed",
		hostaccess.ErrTimeout:       "connection-failed",
		hostaccess.ErrNameUnknown:   "connection-failed",
		hostaccess.ErrConnection:    "connection-failed",
		hostaccess.ErrCapacity:      "",
		hostaccess.ErrUnavailable:   "",
		domain.ErrTargetNotAllowed:  "",
		context.Canceled:            "",
		resource.ErrExecutorInstall: "",
	} {
		if got := recheckReason(fmt.Errorf("wrapped: %w", err)); got != want {
			t.Errorf("recheckReason(%v) = %q, want %q", err, got, want)
		}
	}
}
