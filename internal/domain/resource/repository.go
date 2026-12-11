package resource

import (
	"context"
	"time"
)

// HostRepository is the persistence port for connector-neutral managed Hosts.
// Updates use the generation/revision expected by the caller; status writes
// additionally carry the generation observed by the controller.
type HostRepository interface {
	CreateHost(context.Context, *Host) error
	GetHost(context.Context, int, ID) (*Host, error)
	// ListHosts returns one page of Hosts ordered by ID (see HostListFilter).
	ListHosts(context.Context, HostListFilter) ([]Host, error)
	ListHostKeys(context.Context, HostKeyCursor) ([]HostKey, error)
	UpdateHostSpec(context.Context, int, ID, uint64, uint64, HostSpec, time.Time) error
	UpdateHostMetadata(context.Context, int, ID, uint64, string, int, map[string]string, time.Time) error
	// ObserveHost records a reconcile result; nil keys keep the stored
	// observed host keys.
	ObserveHost(context.Context, int, ID, uint64, HostPhase, []Condition, []ObservedHostKey, time.Time) error
	// TrustHostKeys pins host key fingerprints (see Host.TrustHostKeys) and
	// audits who trusted them: an owner, or the TOFU policy.
	TrustHostKeys(ctx context.Context, workspaceID int, id ID, expectedRevision uint64, fingerprints []string, replace bool, source string, now time.Time) error
	DeleteHost(context.Context, int, ID, uint64) error
}

// OperationRepository persists immutable accepted intent and separately
// versioned execution progress. UpdateOperation must reject stale revisions
// and must not rewrite the accepted operation spec or target snapshots.
type OperationRepository interface {
	CreateOperation(context.Context, *Operation) error
	GetOperation(context.Context, int, ID) (*Operation, error)
	// ListOperations returns one page of summaries, newest first.
	ListOperations(context.Context, OperationListFilter) ([]OperationSummary, error)
	UpdateOperation(context.Context, *Operation, uint64) error
}

// OperationTargetRepository records per-target progress without rewriting the
// whole Operation. Target writes therefore never conflict with each other or
// with operation-level updates such as cancellation, and their cost does not
// grow with the number of targets (AUDIT Q-02, Q-03).
//
// UpdateOperationTarget moves one Pending or Running target forward while the
// Operation is Running or CancelRequested. It returns ErrOperationFinished when
// the target or the Operation is already terminal, and ErrOperationNotFound
// when the Operation does not exist in the workspace.
type OperationTargetRepository interface {
	UpdateOperationTarget(ctx context.Context, workspaceID int, operationID, hostID ID, state TargetState, result *TargetResult) error
	GetOperationState(ctx context.Context, workspaceID int, operationID ID) (OperationState, error)
}

// TargetAttemptRepository records the attempts of a run marked with retry
// (ADR-072 §3). SetTargetAttempts writes only while the target and the
// Operation are Running, honouring the lease fence, and returns
// ErrOperationFinished otherwise, so a cancelled or taken-over run cannot
// start another attempt.
type TargetAttemptRepository interface {
	SetTargetAttempts(ctx context.Context, workspaceID int, operationID, hostID ID, attempts int) error
}

// OperationStore is the Operation persistence port used by the controller and
// the dispatcher.
type OperationStore interface {
	OperationRepository
	OperationTargetRepository
}

// OutputExpiry is the result of one retention sweep (ADR-066).
type OutputExpiry struct {
	Operations int
	Targets    int
}

// OutputExpirer clears the stored output of finished Operations that ended
// before cutoff, keeping state, exit codes and the Operation itself. It
// handles at most limit Operations per call, records one audit event per
// workspace, and is idempotent, so concurrent replicas are harmless.
type OutputExpirer interface {
	ExpireOperationOutput(ctx context.Context, cutoff time.Time, limit int) (OutputExpiry, error)
}

// OperationApprovalRepository records approval decisions (ADR-066).
type OperationApprovalRepository interface {
	// DecideOperationApproval stores a run already moved by Approve, Reject or
	// ExpireApproval (compare-and-swap on expectedRevision) with its approval
	// record and one audit event, in one transaction. The actor of the event
	// is the context's; expiry has none.
	// Unless nil, the Config Policy decision that allowed an approval is
	// stored with it.
	DecideOperationApproval(ctx context.Context, op *Operation, expectedRevision uint64, decision *ConfigPolicyDecision) error
	// ListExpiredApprovals returns up to limit pending runs whose window closed before now.
	ListExpiredApprovals(ctx context.Context, now time.Time, limit int) ([]OperationKey, error)
}

// OperationExport is the document `GET /operations/{id}/export` returns: the
// finished Operation with its output as stored (ADR-066).
type OperationExport struct {
	ExportedAt time.Time  `json:"exportedAt"`
	Operation  *Operation `json:"operation"`
}

// OperationExportRecorder appends the audit event of one export before the
// data leaves the controller, so an export that cannot be recorded is refused.
type OperationExportRecorder interface {
	RecordOperationExport(ctx context.Context, workspaceID int, operationID ID, targets int) error
}

// DetachedTargetRepository persists detached-execution progress (AUDIT/10b
// §1.3) with single-row writes, like OperationTargetRepository.
type DetachedTargetRepository interface {
	// RecordTargetLaunch moves a Pending target to Running with its launch
	// handle, or replaces the handle of a Running target (an unconfirmed
	// launch that the poller confirmed). ErrOperationFinished if the
	// target or Operation is already terminal.
	RecordTargetLaunch(ctx context.Context, workspaceID int, operationID, hostID ID, handle LaunchHandle) error
	// UpdateTargetLive stores a Running target's progress.
	UpdateTargetLive(ctx context.Context, workspaceID int, operationID, hostID ID, live LiveOutput) error
	// ListDetachedTargets returns Running targets with a launch handle of
	// active Operations whose launcher released or lost its lease.
	ListDetachedTargets(ctx context.Context, limit int) ([]DetachedTarget, error)
}

// OperationTargetReader reads one target of an Operation and the
// Operation's state with a single row lookup: no spec decryption, no other
// targets. Credential authorization uses it on every SSH session.
type OperationTargetReader interface {
	GetOperationTarget(ctx context.Context, workspaceID int, operationID, hostID ID) (OperationState, OperationTargetSpec, error)
}

type OperationKey struct {
	WorkspaceID int
	ID          ID
}

// OperationQueueRepository supplies durable level-triggered discovery for
// queued Operations. Notifications may accelerate this scan but are not relied
// on for recovery.
type OperationQueueRepository interface {
	ListQueuedOperations(context.Context, int) ([]OperationKey, error)
}

type OperationHostReferenceRepository interface {
	ListActiveOperationsForHost(context.Context, int, ID) ([]OperationKey, error)
}

type AccessProfileRepository interface {
	CreateAccessProfile(context.Context, *AccessProfile, AccessProfileRevision) error
	GetAccessProfile(context.Context, int, ID) (*AccessProfile, error)
	// ListAccessProfiles returns live (not deleted) profiles ordered by ID,
	// starting after the given ID.
	ListAccessProfiles(ctx context.Context, workspaceID int, after ID, limit int) ([]AccessProfile, error)
	GetAccessProfileRevision(context.Context, int, ID, uint64) (*AccessProfileRevision, error)
	UpdateAccessProfile(context.Context, int, ID, uint64, AccessProfileSpec, int, time.Time) (*AccessProfileRevision, error)
	ListHostsByAccessProfile(context.Context, int, ID) ([]HostKey, error)
	DisableAccessProfile(context.Context, int, ID, uint64, int, time.Time) (*AccessProfileRevision, error)
	DeleteAccessProfile(context.Context, int, ID, int, time.Time) error
}
