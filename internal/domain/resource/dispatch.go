package resource

import (
	"context"
	"time"
)

// Dispatch at most once (ADR-074 §3). The Operation controller commits a
// target Pending -> Running with an attempt number, under the Operation's
// lease fence, and only then hands it to a Dispatcher. The dispatcher holds
// the target's lease while it does remote work and writes the outcome only
// for the attempt it was given. A target found Running is never handed out
// again.
//
// A target whose work is a stored agent command is not handed over: it
// becomes Running in the transaction that stores the command (Enqueue), so it
// is never Running with nothing to deliver.

// Dispatch is one committed attempt on one target.
type Dispatch struct {
	Operation *Operation
	Target    OperationTargetSpec
	Attempt   int
}

// Dispatcher executes committed attempts.
type Dispatcher interface {
	// DispatcherID names the process in a target lease.
	DispatcherID() string
	// Reserve holds capacity for one target of the Operation. It reports
	// false when the dispatcher is full or stopping.
	Reserve(*Operation) (DispatchSlot, bool)
	// Enqueue takes a Pending target whose work is a stored command: it
	// commits the command together with Pending -> Running, or fails the
	// target. false means the target is not of that kind, and the controller
	// commits it and starts the reserved slot. After an error the target is
	// still Pending.
	Enqueue(context.Context, *Operation, OperationTargetSpec) (bool, error)
	// CancelOperation tells the hosts of a cancelled Operation to stop. It
	// is idempotent.
	CancelOperation(context.Context, OperationKey)
}

// DispatchSlot is reserved capacity: exactly one of Start or Release is
// called.
type DispatchSlot interface {
	// Start hands over a committed attempt. It does not block.
	Start(Dispatch)
	Release()
}

// DispatchTarget is what the controller needs to know about one target.
type DispatchTarget struct {
	HostID     ID
	State      TargetState
	ErrorClass string
	Attempt    int
	// LeaseExpiresAt is zero once the dispatcher released the target.
	LeaseExpiresAt time.Time
	// External: the outcome no longer depends on the dispatcher's lease: a
	// detached launch is recorded, or an agent command is stored.
	External bool
}

// DispatchState is an Operation's progress without its spec or output.
type DispatchState struct {
	State   OperationState
	Targets []DispatchTarget
}

// DispatchRepository stores dispatch progress. Writes honour the lease fence
// in the context and return ErrOperationFinished when the target is no longer
// in the state they expect.
type DispatchRepository interface {
	// ListActiveOperationKeys returns Operations with work for the
	// controller, ordered by (workspace, ID), after the given key: Queued,
	// Running, CancelRequested, and PendingApproval past its window.
	ListActiveOperationKeys(ctx context.Context, after OperationKey, now time.Time, limit int) ([]OperationKey, error)
	GetDispatchState(ctx context.Context, workspaceID int, operationID ID) (DispatchState, error)
	// StartTargetDispatch moves a Pending target of a Running Operation to
	// Running with attempt 1 and a lease.
	StartTargetDispatch(ctx context.Context, workspaceID int, operationID, hostID ID, owner string, leaseUntil time.Time) error
	// RenewTargetLease extends the lease the owner holds on the attempt.
	RenewTargetLease(ctx context.Context, workspaceID int, operationID, hostID ID, owner string, attempt int, leaseUntil time.Time) error
	// ReleaseTargetLease ends the lease once the outcome is External.
	ReleaseTargetLease(ctx context.Context, workspaceID int, operationID, hostID ID, owner string, attempt int) error
	// ExpireTargetDispatch finishes a Running target as Interrupted with
	// ErrorClassDispatchLost, only if the attempt matches, its lease expired
	// by now and nothing External can still report it.
	ExpireTargetDispatch(ctx context.Context, workspaceID int, operationID, hostID ID, attempt int, now time.Time) error
	// CompleteTargetAttempt is UpdateOperationTarget for one attempt: a
	// result of an earlier attempt is refused.
	CompleteTargetAttempt(ctx context.Context, workspaceID int, operationID, hostID ID, attempt int, state TargetState, result *TargetResult) error
}

// Error classes of targets nobody can report on.
const (
	ErrorClassDispatchLost  = "dispatch_lost"
	ErrorClassWorkerStopped = "worker_stopped"
)
