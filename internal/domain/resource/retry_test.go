package resource

import (
	"errors"
	"testing"
	"time"
)

func TestRetrySpecBounds(t *testing.T) {
	hostID, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	build := func(run RunSpec) error {
		_, err := NewRunOperation(1, ActorRef{UserID: 1}, OperationSpec{Run: &run,
			Targets: []OperationTargetSpec{{HostID: hostID, HostGeneration: 1, DisplayName: "web-1"}}}, time.Now())
		return err
	}
	run := func(attempts, backoff int, detach bool) RunSpec {
		return RunSpec{Argv: []string{"uptime"}, TimeoutSeconds: 60, Concurrency: 1, Detach: detach,
			Retry: &RetrySpec{MaxAttempts: attempts, BackoffSeconds: backoff}}
	}
	for _, ok := range []RunSpec{run(2, 1, false), run(5, 300, false)} {
		if err := build(ok); err != nil {
			t.Errorf("%+v refused: %v", *ok.Retry, err)
		}
	}
	for _, bad := range []RunSpec{run(0, 1, false), run(1, 1, false), run(6, 1, false), run(2, 0, false), run(2, 301, false), run(2, 1, true)} {
		if err := build(bad); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%+v detach=%t: err = %v", *bad.Retry, bad.Detach, err)
		}
	}
}

func TestRetryDelayDoublesAndIsCapped(t *testing.T) {
	spec := RetrySpec{MaxAttempts: 5, BackoffSeconds: 100}
	for attempt, want := range map[int]time.Duration{1: 100 * time.Second, 2: 200 * time.Second, 3: 300 * time.Second, 4: 300 * time.Second} {
		if got := spec.Delay(attempt); got != want {
			t.Errorf("Delay(%d) = %s, want %s", attempt, got, want)
		}
	}
}
