package core

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// GetOperationState answers like the rest of the database; the Operation is
// cancelled from cancelled on.
type awayStore struct {
	outageStore
	cancelled time.Time
}

func (s *awayStore) GetOperationState(ctx context.Context, _ domain.WorkspaceID, _ resource.ID) (resource.OperationState, error) {
	if err := s.answer(ctx); err != nil {
		return "", err
	}
	if !s.cancelled.IsZero() && !time.Now().Before(s.cancelled) {
		return resource.OperationCancelRequested, nil
	}
	return resource.OperationRunning, nil
}

func answerSink(ctx context.Context, store *awayStore) *Sink {
	s := outageSink(ctx, &store.outageStore)
	s.Operations = store
	return s
}

// Before a target starts, a database that is away is waited for, for a bounded
// time; an answer, a cancel, the deadline and the end of the lease end it.
func TestUntilAnswered(t *testing.T) {
	const never = 24 * time.Hour
	for name, tc := range map[string]struct {
		back      time.Duration // when the database answers again
		hang      bool
		cancelled time.Duration
		deadline  time.Duration
		leaseEnds time.Duration
		want      error
		after     time.Duration // the most it may take
		starts    int
	}{
		"back after a restart":         {back: 5 * time.Second, after: 8 * time.Second, starts: 1},
		"back after a hang":            {back: 15 * time.Second, hang: true, after: 25 * time.Second, starts: 1},
		"away for good":                {back: never, want: resource.ErrNoAnswer, after: answerWithin + 3*time.Second},
		"cancelled meanwhile":          {back: 5 * time.Second, cancelled: time.Second, want: ErrCancelledBeforeStart, after: 8 * time.Second},
		"deadline meanwhile":           {back: never, deadline: 10 * time.Second, want: ErrDeadlineBeforeStart, after: 10 * time.Second},
		"lease lost or worker stopped": {back: never, leaseEnds: 7 * time.Second, want: resource.ErrNoAnswer, after: 7 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				began := time.Now()
				store := &awayStore{outageStore: outageStore{down: began, up: began.Add(tc.back), hang: tc.hang}}
				if tc.cancelled > 0 {
					store.cancelled = began.Add(tc.cancelled)
				}
				var deadline *time.Time
				if tc.deadline > 0 {
					at := began.Add(tc.deadline)
					deadline = &at
				}
				lease, end := context.WithCancel(t.Context())
				defer end()
				if tc.leaseEnds > 0 {
					time.AfterFunc(tc.leaseEnds, end)
				}
				s := answerSink(t.Context(), store)
				starts := 0
				err := s.ReadUntilAnswered(lease, lease, resource.OperationKey{WorkspaceID: 1, ID: "op"}, deadline, func(ctx context.Context) error {
					if err := store.answer(ctx); err != nil {
						return err
					}
					starts++
					return nil
				})
				if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) || starts != tc.starts {
					t.Fatalf("err = %v, started %d times; want %v, %d", err, starts, tc.want, tc.starts)
				}
				if took := time.Since(began); took > tc.after {
					t.Fatalf("took %s, want at most %s", took, tc.after)
				}
			})
		})
	}
}

// Everything but a database that did not answer is final: it is not tried again.
func TestAnAnswerIsNotAskedForAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := answerSink(t.Context(), &awayStore{})
		key := resource.OperationKey{WorkspaceID: 1, ID: "op"}
		calls := 0
		for _, answer := range []error{nil, resource.ErrHostNotFound, resource.ErrAccessProfileNotFound, resource.ErrOperationNotFound} {
			calls = 0
			if err := s.ReadUntilAnswered(t.Context(), t.Context(), key, nil, func(context.Context) error { calls++; return answer }); !errors.Is(err, answer) || calls != 1 {
				t.Errorf("read %v: err = %v after %d calls", answer, err, calls)
			}
		}
		for _, sent := range []error{resource.ErrSSHConnection, resource.ErrExecutorNoReply, resource.ErrHostAccessUnavailable, context.DeadlineExceeded} {
			calls = 0
			if err := s.UntilAnswered(t.Context(), key, nil, func() error { calls++; return sent }); !errors.Is(err, sent) || calls != 1 {
				t.Errorf("send %v: err = %v after %d calls", sent, err, calls)
			}
		}
	})
}

// A stop does not keep a database that answers from being read: only the wait
// ends with the lease.
func TestAReadIsNotCutOffByTheLease(t *testing.T) {
	s := answerSink(t.Context(), &awayStore{})
	lease, end := context.WithCancel(t.Context())
	end()
	err := s.ReadUntilAnswered(t.Context(), lease, resource.OperationKey{WorkspaceID: 1, ID: "op"}, nil, func(ctx context.Context) error { return ctx.Err() })
	if err != nil {
		t.Fatal(err)
	}
}
