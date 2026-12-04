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
	build := func(attempts, backoff int, detach bool) error {
		_, err := NewOperation(1, ActorRef{UserID: 1}, OperationSpec{Task: ExecTask([]string{"uptime"}, detach, 60), Concurrency: 1,
			Retry:   &RetrySpec{MaxAttempts: attempts, BackoffSeconds: backoff},
			Targets: []OperationTargetSpec{{HostID: hostID, HostGeneration: 1, DisplayName: "web-1"}}}, time.Now())
		return err
	}
	for _, ok := range [][2]int{{2, 1}, {5, 300}} {
		if err := build(ok[0], ok[1], false); err != nil {
			t.Errorf("%v refused: %v", ok, err)
		}
	}
	for _, bad := range [][2]int{{0, 1}, {1, 1}, {6, 1}, {2, 0}, {2, 301}} {
		if err := build(bad[0], bad[1], false); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%v: err = %v", bad, err)
		}
	}
	if err := build(2, 1, true); !errors.Is(err, ErrInvalidResource) {
		t.Errorf("detached with retry: err = %v", err)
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
