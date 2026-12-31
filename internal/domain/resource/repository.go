package resource

import (
	"context"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// HostRepository is the persistence port for connector-neutral managed Hosts.
// Updates use the generation/revision expected by the caller; status writes
// additionally carry the generation observed by the controller.
type HostRepository interface {
	CreateHost(context.Context, *Host) error
	GetHost(context.Context, domain.WorkspaceID, ID) (*Host, error)
	// HostEnvironments reads with one query the environment that each of the
	// Hosts is in. A Host that the workspace does not have is left out.
	HostEnvironments(context.Context, domain.WorkspaceID, []ID) (map[ID]int, error)
	// ListHosts returns one page of Hosts ordered by ID (see HostListFilter).
	ListHosts(context.Context, HostListFilter) ([]Host, error)
	ListHostKeys(context.Context, HostKeyCursor) ([]HostKey, error)
	UpdateHostSpec(ctx context.Context, cmd UpdateHostSpecCommand) error
	UpdateHostMetadata(ctx context.Context, cmd UpdateHostMetadataCommand) error
	// ObserveHost records a reconcile result.
	ObserveHost(ctx context.Context, cmd ObserveHostCommand) error
	// TrustHostKeys pins host key fingerprints (see Host.TrustHostKeys) and
	// audits who trusted them: an owner, or the TOFU policy.
	TrustHostKeys(ctx context.Context, cmd TrustHostKeysCommand) error
	DeleteHost(context.Context, domain.WorkspaceID, ID, uint64) error
}

// OperationRepository persists immutable accepted intent and separately
// versioned execution progress. UpdateOperation must reject stale revisions
// and must not rewrite the accepted operation spec or target snapshots.
type OperationRepository interface {
	CreateOperation(context.Context, *Operation) error
	GetOperation(context.Context, domain.WorkspaceID, ID) (*Operation, error)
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
	UpdateOperationTarget(ctx context.Context, cmd UpdateOperationTargetCommand) error
	GetOperationState(ctx context.Context, workspaceID domain.WorkspaceID, operationID ID) (OperationState, error)
}

// TargetAttemptRepository records the attempts of a run marked with retry
// (ADR-072 §3). SetTargetAttempts writes only while the target and the
// Operation are Running, honouring the lease fence, and returns
// ErrOperationFinished otherwise, so a cancelled or taken-over run cannot
// start another attempt.
type TargetAttemptRepository interface {
	SetTargetAttempts(ctx context.Context, workspaceID domain.WorkspaceID, operationID, hostID ID, attempts int) error
}

// OperationStore is the Operation persistence port used by the controller and
// the dispatcher.
type OperationStore interface {
	OperationRepository
	OperationTargetRepository
}

// OutputExpiry is the result of one retention sweep (ADR-066).
type OutputExpiry struct {
	// Examined counts the finished Operations looked at, with or without
	// output. Fewer than the limit means nothing is left.
	Examined int
	// Operations and Targets count those whose output was cleared.
	Operations int
	Targets    int
}

// OutputExpirer clears the stored output of finished Operations that ended
// before cutoff, keeping state, exit codes and the Operation itself. It
// looks at no more than limit Operations per call and at each only once, records one audit event per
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
	RecordOperationExport(ctx context.Context, workspaceID domain.WorkspaceID, operationID ID, targets int) error
}

// IssuedLines is the audit event of the allow list lines handed out for a Host.
type IssuedLines struct {
	HostID  ID
	Details map[string]string
}

// ExecutorLinesRecorder appends one audit event for each Host, or none, before
// the lines leave the controller, so that none are handed out unrecorded.
type ExecutorLinesRecorder interface {
	RecordExecutorLines(ctx context.Context, workspaceID domain.WorkspaceID, issued []IssuedLines) error
}

// DetachedTargetRepository persists detached-execution progress (AUDIT/10b
// §1.3) with single-row writes, like OperationTargetRepository.
type DetachedTargetRepository interface {
	// RecordTargetLaunch moves a Pending target to Running with its launch
	// handle, or replaces the handle of a Running target (an unconfirmed
	// launch that the poller confirmed). ErrOperationFinished if the
	// target or Operation is already terminal.
	RecordTargetLaunch(ctx context.Context, workspaceID domain.WorkspaceID, operationID, hostID ID, handle LaunchHandle) error
	// UpdateTargetLive stores a Running target's progress.
	UpdateTargetLive(ctx context.Context, workspaceID domain.WorkspaceID, operationID, hostID ID, live LiveOutput) error
	// ListDetachedTargets returns Running targets with a launch handle of
	// active Operations whose launcher released or lost its lease. It opens
	// no output: Live is empty. A target whose handle cannot be read is
	// listed as Unreadable, with the latest deadline it can have.
	ListDetachedTargets(ctx context.Context, limit int) ([]DetachedTarget, error)
	// GetTargetLive returns a Running target's progress, empty before the
	// first. ErrTargetUnreadable if the stored value cannot be opened,
	// ErrOperationFinished if the target no longer runs.
	GetTargetLive(ctx context.Context, workspaceID domain.WorkspaceID, operationID, hostID ID) (LiveOutput, error)
}

// OperationTargetReader reads one target of an Operation and the
// Operation's state with a single row lookup: no spec decryption, no other
// targets. Credential authorization uses it on every SSH session.
type OperationTargetReader interface {
	GetOperationTarget(ctx context.Context, workspaceID domain.WorkspaceID, operationID, hostID ID) (OperationState, OperationTargetSpec, error)
}

// OperationView is an Operation as it was read for those who follow it.
// Several share one, so nothing in it is changed.
type OperationView struct {
	Operation *Operation
	// Versions holds a value for each of the Operation's targets that changes
	// whenever the target or its output does.
	Versions []string
}

// OperationViewReader reads an Operation again and again.
type OperationViewReader interface {
	// RefreshOperation reads the Operation as GetOperation does, but takes the
	// targets that did not change since previous from there and does not open
	// their output. Without previous it reads everything.
	RefreshOperation(ctx context.Context, workspaceID domain.WorkspaceID, id ID, previous *OperationView) (*OperationView, error)
}

type OperationKey struct {
	WorkspaceID domain.WorkspaceID
	ID          ID
}

// OperationQueueRepository supplies durable level-triggered discovery for
// queued Operations. Notifications may accelerate this scan but are not relied
// on for recovery.
type OperationQueueRepository interface {
	ListQueuedOperations(context.Context, int) ([]OperationKey, error)
}

type OperationHostReferenceRepository interface {
	ListActiveOperationsForHost(context.Context, domain.WorkspaceID, ID) ([]OperationKey, error)
}

type AccessProfileRepository interface {
	CreateAccessProfile(context.Context, *AccessProfile, AccessProfileRevision) error
	GetAccessProfile(context.Context, domain.WorkspaceID, ID) (*AccessProfile, error)
	// ListAccessProfiles returns live (not deleted) profiles ordered by ID,
	// starting after the given ID.
	ListAccessProfiles(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]AccessProfile, error)
	GetAccessProfileRevision(context.Context, domain.WorkspaceID, ID, uint64) (*AccessProfileRevision, error)
	UpdateAccessProfile(ctx context.Context, cmd UpdateAccessProfileCommand) (*AccessProfileRevision, error)
	ListHostsByAccessProfile(context.Context, domain.WorkspaceID, ID) ([]HostKey, error)
	DisableAccessProfile(ctx context.Context, cmd DisableAccessProfileCommand) (*AccessProfileRevision, error)
	DeleteAccessProfile(context.Context, domain.WorkspaceID, ID, int, time.Time) error
}
