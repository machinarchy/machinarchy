package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Sink is what an adapter reports to and holds leases with. All fields are
// required except Wake.
type Sink struct {
	Operations resource.DispatchStore
	Progress   resource.DispatchRepository
	// Owner is what the process writes as the owner of target and poll leases.
	Owner    string
	LeaseTTL time.Duration
	Logger   *slog.Logger
	Metrics  *Metrics
	// Wake, when set, asks the controller to look at an Operation again.
	Wake func(resource.OperationKey)
	// Context ends when the process stops dispatching; remote work derives
	// from it.
	Context context.Context
}

// Base ends when the dispatcher stops.
func (s *Sink) Base() context.Context { return s.Context }

// WakeOperation asks the controller to look at the Operation again.
func (s *Sink) WakeOperation(key resource.OperationKey) {
	if s.Wake != nil {
		s.Wake(key)
	}
}

// Panic counts and logs a recovered panic.
func (s *Sink) Panic(message string, recovered any, args ...any) {
	s.Metrics.Panics.Inc()
	s.Logger.Error(message, append(args, "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))...)
}

// Lease keeps one target's lease while its remote work runs. The returned
// context ends when the worker stops or the lease cannot be kept: remote
// work stops as soon as ownership is uncertain.
func (s *Sink) Lease(key resource.OperationKey, hostID resource.ID, attempt func() int) (context.Context, func()) {
	ctx, cancel := context.WithCancel(s.Context)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(s.LeaseTTL / 4)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				err := s.Progress.RenewTargetLease(ctx, resource.RenewTargetLeaseCommand{
					WorkspaceID: key.WorkspaceID,
					OperationID: key.ID,
					HostID:      hostID,
					Owner:       s.Owner,
					Attempt:     attempt(),
					LeaseUntil:  now.Add(s.LeaseTTL),
				})
				if err != nil {
					if ctx.Err() == nil && !errors.Is(err, resource.ErrOperationFinished) {
						s.Logger.Warn("renew Operation target lease failed", "operation_id", key.ID, "host_id", hostID, "error", err)
					}
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() {
		close(stop)
		<-done
		cancel()
	}
}

// ReleaseLease marks a target whose outcome no longer depends on this
// process.
func (s *Sink) ReleaseLease(ctx context.Context, key resource.OperationKey, hostID resource.ID, attempt int) {
	err := s.Progress.ReleaseTargetLease(ctx, resource.ReleaseTargetLeaseCommand{
		WorkspaceID: key.WorkspaceID,
		OperationID: key.ID,
		HostID:      hostID,
		Owner:       s.Owner,
		Attempt:     attempt,
	})
	if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
		s.Logger.Warn("release Operation target lease failed", "operation_id", key.ID, "host_id", hostID, "error", err)
	}
}

func (s *Sink) WatchCancellation(ctx context.Context, key resource.OperationKey, cancel context.CancelFunc) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state, err := s.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID)
			if err == nil && state == resource.OperationCancelRequested {
				cancel()
				return
			}
		}
	}
}

// Complete records one target's outcome with a single-row write
// (AUDIT Q-02, Q-03). Because it no longer competes on the Operation
// revision, it cannot be starved by conflicts; transient database errors are
// retried with jittered backoff, and a result that still cannot be stored is
// logged with its real error. A terminal target or Operation is final.
func (s *Sink) Complete(ctx context.Context, key resource.OperationKey, hostID resource.ID, state resource.TargetState, result *resource.TargetResult) {
	s.Report(ctx, key, hostID, 0, state, result)
}

// Report is Complete for one attempt (0: any): the outcome of an
// earlier attempt is refused.
func (s *Sink) Report(ctx context.Context, key resource.OperationKey, hostID resource.ID, attempt int, state resource.TargetState, result *resource.TargetResult) {
	delay := 50 * time.Millisecond
	for try := 1; ; try++ {
		var err error
		if attempt == 0 {
			err = s.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
				WorkspaceID: key.WorkspaceID,
				OperationID: key.ID,
				HostID:      hostID,
				State:       state,
				Result:      result,
			})
		} else {
			err = s.Progress.CompleteTargetAttempt(ctx, resource.CompleteTargetAttemptCommand{
				WorkspaceID: key.WorkspaceID,
				OperationID: key.ID,
				HostID:      hostID,
				Attempt:     attempt,
				State:       state,
				Result:      result,
			})
		}
		if err == nil {
			s.Metrics.Targets.WithLabelValues(string(state)).Inc()
		}
		if err == nil || errors.Is(err, resource.ErrOperationFinished) || errors.Is(err, resource.ErrOperationNotFound) {
			return
		}
		if try == 6 || ctx.Err() != nil {
			s.Logger.Error("persist Operation target result failed", "operation_id", key.ID, "host_id", hostID,
				"target_state", state, "attempts", try, "error", err)
			return
		}
		timer := time.NewTimer(delay/2 + time.Duration(rand.Int64N(int64(delay)))) // #nosec G404 -- retry jitter only
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		delay *= 2
	}
}
