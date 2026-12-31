package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Audit actions. Details never contain credentials; see SanitizeAuditDetails.
const (
	AuditUserCreated = "user.created"
	// AuditEnvironmentProtection records an environment protected or unprotected.
	AuditEnvironmentProtection = "environment.protection_changed"
	// AuditEnvironmentAccess records another default access entry, or none.
	AuditEnvironmentAccess = "environment.default_access_changed"
	// AuditEnvironmentCreated and AuditEnvironmentDeleted record an environment
	// made or removed; a delete names how many member roles and token scopes went with it.
	AuditEnvironmentCreated = "environment.created"
	AuditEnvironmentDeleted = "environment.deleted"
	// Access Profile lifecycle. Before 120.7 a deletion was recorded as
	// resource_host.updated with {"action":"tombstoned"}; old events keep that name.
	AuditAccessProfileCreated = "access_profile.created"
	AuditAccessProfileRevised = "access_profile.revised"
	AuditAccessProfileDeleted = "access_profile.deleted"
	AuditMemberRoleChanged    = "member.role_changed"
	AuditMemberRemoved        = "member.removed"
	// AuditMemberEnvironmentRoleChanged records a member's role in one environment set or cleared (ADR-111).
	AuditMemberEnvironmentRoleChanged = "member.environment_role_changed"
	AuditMemberInvited                = "member.invited"
	AuditMemberInviteRevoked          = "member.invite_revoked"
	AuditMemberJoined                 = "member.joined"
	AuditMemberAdded                  = "member.added"
	AuditMemberLinkReissued           = "member.link_reissued"
	// AuditPruned records an owner removing old events behind a checkpoint
	// (ADR-061); it is the first event after the checkpoint.
	AuditPruned              = "audit.pruned"
	AuditHostCreated         = "host.created"
	AuditHostUpdated         = "host.updated"
	AuditHostDeleted         = "host.deleted"
	AuditHostLabelsPatched   = "host.labels_patched"
	AuditResourceHostCreated = "resource_host.created"
	// AuditResourceHostJoined records a server that added itself with a join
	// token (ADR-129).
	AuditResourceHostJoined  = "resource_host.joined"
	AuditResourceHostUpdated = "resource_host.updated"
	AuditResourceHostDeleted = "resource_host.deleted"
	// AuditResourceHostForgotten records why a host that stayed silent was
	// removed (ADR-129 §5).
	AuditResourceHostForgotten = "resource_host.forgotten"
	// AuditResourceHostKeyTrusted records pinned SSH host keys and who trusted them.
	AuditResourceHostKeyTrusted = "resource_host.host_key_trusted"
	// AuditSessionRevoked records one login session ended before its expiry
	// (logout, or revoked from the session list).
	AuditSessionRevoked = "auth.session_revoked"
	// AuditSessionsRevoked records "log out everywhere".
	AuditSessionsRevoked = "auth.sessions_revoked"
	// AuditPasswordChanged records a password change; every session of the
	// user was revoked with it, and the API tokens if the user asked
	// (details tokens_revoked and tokens_live).
	AuditPasswordChanged = "user.password_changed"
	// The second factor of an account (ADR-123). Details say whether a setup
	// replaced one, who removed it, how many sessions ended and how many
	// recovery codes are left; never a key or a code.
	AuditSecondFactorSet     = "user.second_factor_set"
	AuditSecondFactorRemoved = "user.second_factor_removed"
	AuditRecoveryCodeUsed    = "user.recovery_code_used"
	// AuditCodesStopped records too many wrong codes on one account: whoever
	// sent them has its password or a session.
	AuditCodesStopped = "auth.second_factor_stopped"
	// AuditLoginThrottled records an account entering login backoff after
	// repeated failures (AUDIT S-09), once per window.
	AuditLoginThrottled = "auth.login_throttled"
	// AuditLoginFailed records the first failed login of an existing account
	// in a throttle window (24.1); details carry the client network and
	// reason only, never the submitted identifier or password. Unknown
	// accounts have no workspace and are logged and counted instead.
	AuditLoginFailed = "auth.login_failed"
	// AuditTokenRejected records a credential refused with 401 that belongs to
	// a workspace (24.1): an ended session or a stored API token. Deduplicated
	// per API token, or per user for sessions; see RejectedToken.
	AuditTokenRejected = "auth.token_rejected" // #nosec G101 -- an action name, not a credential
	// AuditResourceHostKeyChanged records a host that started presenting
	// an untrusted key (Ready reason HostKeyChanged), once per transition.
	AuditResourceHostKeyChanged = "resource_host.host_key_changed"
	// AuditAuthzDenied records an authenticated principal refused by a
	// permission, owner, or human-session rule (ADR-040). Deduplicated per
	// actor, permission, and route; see DeniedAttempt.
	AuditAuthzDenied = "authz.denied"
	// Host Group changes (ADR-071); details carry the name, revision and a
	// checksum of the definition.
	AuditHostGroupCreated = "host_group.created"
	AuditHostGroupUpdated = "host_group.updated"
	AuditHostGroupDeleted = "host_group.deleted"

	AuditConfigurationCreated   = "configuration.created"
	AuditConfigurationPublished = "configuration.published"
	AuditConfigurationDeleted   = "configuration.deleted"
	// Config Policy writes (ADR-089 §5); details carry the name, revision and
	// digest.
	AuditConfigPolicyCreated   = "config_policy.created"
	AuditConfigPolicyPublished = "config_policy.published"
	AuditConfigPolicyDeleted   = "config_policy.deleted"
	// An enforcing Config Policy stopped a change (ADR-092 §5). The target is
	// the assignment.
	AuditConfigPolicyBlocked = "config_policy.blocked"
	// Host Relationship writes (ADR-091 §2).
	AuditHostRelationshipCreated = "host_relationship.created"
	AuditHostRelationshipDeleted = "host_relationship.deleted"
	// Workflow writes (ADR-088 §9); details carry the name and version only.
	AuditWorkflowCreated   = "workflow.created"
	AuditWorkflowPublished = "workflow.published"
	// Run template writes (ADR-106 §3); details carry the name and revision.
	AuditRunTemplateCreated   = "run_template.created"
	AuditRunTemplatePublished = "run_template.published"
	AuditRunTemplateDeleted   = "run_template.deleted"
	AuditImportSaved          = "import.saved"
	AuditImportRemoved        = "import.removed"
	// Workflow runs; the target is the workflow and the details name the run.
	AuditWorkflowRunCreated             = "workflow.run_created"
	AuditWorkflowRunBatchStarted        = "workflow.run_batch_started"
	AuditWorkflowRunApprovalRequested   = "workflow.run_approval_requested"
	AuditWorkflowRunApproved            = "workflow.run_approved"
	AuditWorkflowRunConfirmed           = "workflow.run_confirmed" // by the only owner (ADR-123 §6), as the three others
	AuditWorkflowRunRejected            = "workflow.run_rejected"
	AuditWorkflowRunPaused              = "workflow.run_paused"
	AuditWorkflowRunResumed             = "workflow.run_resumed"
	AuditWorkflowRunAborted             = "workflow.run_aborted"
	AuditWorkflowRunCompleted           = "workflow.run_completed"
	AuditWorkflowRunCompensationStarted = "workflow.run_compensation_started"

	AuditConfigAssignmentCreated          = "config_assignment.created"
	AuditConfigAssignmentUpdated          = "config_assignment.updated"
	AuditConfigAssignmentDeleted          = "config_assignment.deleted"
	AuditConfigAssignmentPromoted         = "config_assignment.promoted"
	AuditConfigAssignmentRolledBack       = "config_assignment.rolled_back"
	AuditConfigAssignmentPlanned          = "config_assignment.planned"
	AuditConfigAssignmentApplied          = "config_assignment.applied"
	AuditConfigAssignmentRolloutCreated   = "config_assignment.rollout_created"
	AuditConfigAssignmentRolloutReleased  = "config_assignment.rollout_batch_released"
	AuditConfigAssignmentRolloutPaused    = "config_assignment.rollout_paused"
	AuditConfigAssignmentRolloutAborted   = "config_assignment.rollout_aborted"
	AuditConfigAssignmentRolloutCompleted = "config_assignment.rollout_completed"
	AuditConfigAssignmentRolloutApproved  = "config_assignment.rollout_approved"
	AuditConfigAssignmentRolloutConfirmed = "config_assignment.rollout_confirmed"
	AuditConfigAssignmentRolloutRejected  = "config_assignment.rollout_rejected"
	AuditConfigAssignmentRolloutResumed   = "config_assignment.rollout_resumed"
	// The canary finished and the other Hosts need a second approval (ADR-087 §4).
	AuditConfigAssignmentRolloutApprovalRequested = "config_assignment.rollout_approval_requested"
	// A health gate between batches (ADR-086 §5).
	AuditConfigAssignmentRolloutGateStarted   = "config_assignment.rollout_gate_started"
	AuditConfigAssignmentRolloutGatePassed    = "config_assignment.rollout_gate_passed" // #nosec G101 -- an audit action name, not a credential
	AuditConfigAssignmentRolloutGateFailed    = "config_assignment.rollout_gate_failed"
	AuditConfigAssignmentEnforcementApproved  = "config_assignment.enforcement_approved"
	AuditConfigAssignmentEnforcementConfirmed = "config_assignment.enforcement_confirmed"
	// A maintenance window or suppression was set or ended early (vision F3).
	AuditConfigAssignmentEnforcementPaused  = "config_assignment.enforcement_paused"
	AuditConfigAssignmentEnforcementResumed = "config_assignment.enforcement_resumed"
	// Schedule changes (ADR-073 §8). Details carry the name, revision and a
	// checksum of the definition, never arguments.
	AuditScheduleCreated  = "schedule.created"
	AuditScheduleUpdated  = "schedule.updated"
	AuditScheduleEnabled  = "schedule.enabled"
	AuditScheduleDisabled = "schedule.disabled"
	AuditScheduleDeleted  = "schedule.deleted"
	// Written by the scheduler: why nothing was created for a scheduled time.
	AuditScheduleSuspended = "schedule.suspended"
	AuditScheduleRefused   = "schedule.refused"
	AuditScheduleSkipped   = "schedule.skipped"
	AuditScheduleMissed    = "schedule.missed"
	// AuditAccessCredentialRotated records an Access Profile repointed to
	// another version of its secret (ADR-064); details carry ids and versions only.
	AuditAccessCredentialRotated = "access.credential_rotated"
	// AuditOperationOutputExpired records one retention sweep that cleared
	// run output (ADR-066); details carry counts and the cutoff only.
	AuditOperationOutputExpired = "operation.output_expired"
	// AuditWorkDeleted records one batch of finished work that reached its age
	// and was deleted (ADR-119); details carry the kind, counts and the cutoff.
	AuditWorkDeleted = "retention.work_deleted"
	// AuditOperationExported records one export of a finished run's output
	// (ADR-066); details carry the target count only.
	AuditOperationExported = "operation.exported"
	// Run approval decisions (ADR-066): who decided is the audit actor; expiry is the system's.
	AuditOperationApproved        = "operation.approved"
	AuditOperationConfirmed       = "operation.confirmed"
	AuditOperationRejected        = "operation.rejected"
	AuditOperationApprovalExpired = "operation.approval_expired"
	// AuditExecutorPrepare records what an approved executor.prepare run is
	// about to change as root, AuditExecutorPrepared how that ended (ADR-133 §6);
	// no credential is recorded.
	AuditExecutorPrepare  = "executor.prepare"
	AuditExecutorPrepared = "executor.prepared"
	// AuditExecutorLinesIssued: an owner was given lines to paste on a Host (ADR-135 §5).
	AuditExecutorLinesIssued = "executor.lines_issued"
	// Runtime-configuration and Secret Store changes (ADR-083). Details carry
	// revisions, versions, checksums, key IDs and purposes only.
	AuditRuntimeConfigSeeded    = "runtime_config.seeded"
	AuditRuntimeConfigPublished = "runtime_config.published"
	// AuditSecretResolved records a configuration secret sent to a Host
	// (ADR-079 §3); never its value.
	AuditSecretResolved     = "secret.resolved"      // #nosec G101 -- an action name, not a credential
	AuditSecretCreated      = "secret.created"       // #nosec G101 -- an action name, not a credential
	AuditSecretRotated      = "secret.rotated"       // #nosec G101 -- an action name, not a credential
	AuditSecretRetired      = "secret.retired"       // #nosec G101 -- an action name, not a credential
	AuditSecretDEKRewrapped = "secret.dek_rewrapped" // #nosec G101 -- an action name, not a credential
	// AuditSecretKeyGenerated records an SSH key Machinarchy generated: the
	// version and the public key's fingerprint, never the key (ADR-108 §4).
	AuditSecretKeyGenerated = "secret.key_generated" // #nosec G101 -- an action name, not a credential
	// AuditSecretVersionRetired records one secret version retired (ADR-064).
	AuditSecretVersionRetired = "secret.version_retired"
	AuditAPITokenCreated      = "api_token.created"
	AuditAPITokenRevoked      = "api_token.revoked"
	AuditAgentRegistered      = "agent.registered"
	AuditAgentRevoked         = "agent.revoked"
	AuditAgentShared          = "agent.shared_identity"
	AuditAgentTrusted         = "agent.identity_trusted"
	// AuditAgentReEnrolled records a known key enrolling again, which replaces
	// the host name and other facts stored for the agent.
	AuditAgentReEnrolled = "agent.re_enrolled"
	// Enrolment tokens (AUDIT M-4); the secret is never recorded.
	AuditAgentEnrollmentTokenIssued  = "agent.enrollment_token_issued"
	AuditAgentEnrollmentTokenRevoked = "agent.enrollment_token_revoked"
	// Join tokens (ADR-129); the secret is never recorded.
	AuditJoinTokenCreated = "join_token.created" //nolint:gosec // an action, not a credential
	AuditJoinTokenRevoked = "join_token.revoked" //nolint:gosec // an action, not a credential
	// AuditAgentHostBound records an agent bound to a managed host by a
	// per-host enrolment token (ADR-057).
	AuditAgentHostBound = "agent.host_bound"
	// Controller signing keys (AUDIT M-3, Phase 16); key material is never
	// recorded, only the key's ID and public key.
	AuditAgentSigningKeyCreated   = "agent.signing_key_created"
	AuditAgentSigningKeyActivated = "agent.signing_key_activated"
	AuditAgentSigningKeyDiscarded = "agent.signing_key_discarded"

	AuditRunCreated         = "run.created"
	AuditRunCancelRequested = "run.cancel_requested"
	AuditRunFinished        = "run.finished"
	AuditRunInterrupted     = "run.interrupted"
	AuditOperationCreated   = "operation.created"
	AuditOperationUpdated   = "operation.updated"

	AuditTargetUser          = "user"
	AuditTargetPermission    = "permission"
	AuditTargetTrail         = "audit_trail"
	AuditTargetInvitation    = "member_invitation"
	AuditTargetEnvironment   = "environment"
	AuditTargetHost          = "host"
	AuditTargetResourceHost  = "resource_host"
	AuditTargetHostGroup     = "host_group"
	AuditTargetConfiguration = "configuration"
	AuditTargetAssignment    = "config_assignment"
	AuditTargetWorkflow      = "workflow"
	AuditTargetRunTemplate   = "run_template"
	AuditTargetImport        = "import"
	AuditTargetConfigPolicy  = "config_policy"
	// AuditTargetHostRelationship is a declared Host Relationship.
	AuditTargetHostRelationship = "host_relationship"
	AuditTargetSchedule         = "schedule"
	AuditTargetAPIToken         = "api_token"
	AuditTargetRun              = "run"
	AuditTargetOperation        = "operation"
	AuditTargetAgent            = "agent"
	AuditTargetEnrollment       = "agent_enrollment_token"
	AuditTargetJoinToken        = "join_token"
	AuditTargetSigningKey       = "agent_signing_key"
	AuditTargetRuntimeConfig    = "runtime_config"
	AuditTargetSecret           = "secret" //nolint:gosec // a target type, not a credential

	AuditOutcomeSuccess = "success"
	// AuditOutcomeDenied records a refused attempt, such as a login in
	// backoff (AUDIT S-09).
	AuditOutcomeDenied = "denied"

	// AuditGenesisHash is the previous hash of a workspace's first event.
	AuditGenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

	maxAuditDetails = 20
	// MaxAuditDetailValue is how many characters of a detail an event holds; a
	// longer one is cut.
	MaxAuditDetailValue = 256

	// MinAuditPruneAge is how old the newest removed event must be, so recent
	// evidence cannot be pruned.
	MinAuditPruneAge = 30 * 24 * time.Hour

	// DefaultAuditPageSize and MaxAuditPageSize bound event listings.
	DefaultAuditPageSize = 100
	MaxAuditPageSize     = 500
)

var (
	auditDetailKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	auditPlanID    = regexp.MustCompile(`^[0-9a-fA-F-]{1,64}$`)
)

// AuditActor identifies who caused a change. The zero value means the system
// itself (for example a background or maintenance path with no caller).
type AuditActor struct {
	UserID     int
	Username   string
	APITokenID int
	RequestID  string
	// Source names the entry point, such as "api", "signup", or "bootstrap".
	Source string
}

type auditActorKey struct{}

// WithAuditActor attaches the actor to ctx. Stores read it when they record the
// audit event for a mutation, in the same transaction as the mutation.
func WithAuditActor(ctx context.Context, actor AuditActor) context.Context {
	return context.WithValue(ctx, auditActorKey{}, actor)
}

// AuditActorFrom returns the actor attached to ctx, if any.
func AuditActorFrom(ctx context.Context) (AuditActor, bool) {
	actor, ok := ctx.Value(auditActorKey{}).(AuditActor)
	return actor, ok
}

// AuditEvent is one append-only record. Events of a workspace form a hash
// chain: each event's Hash covers its own fields and the previous event's Hash,
// so editing, removing, or reordering an earlier event is detectable.
type AuditEvent struct {
	ID            int64             `json:"id"`
	WorkspaceID   WorkspaceID       `json:"-"`
	OccurredAt    time.Time         `json:"occurredAt"`
	ActorUserID   int               `json:"actorUserId,omitempty"`
	ActorUsername string            `json:"actorUsername,omitempty"`
	ActorTokenID  int               `json:"actorTokenId,omitempty"`
	RequestID     string            `json:"requestId,omitempty"`
	Source        string            `json:"source,omitempty"`
	Action        string            `json:"action"`
	TargetType    string            `json:"targetType"`
	TargetID      string            `json:"targetId,omitempty"`
	Outcome       string            `json:"outcome"`
	Details       map[string]string `json:"details"`
	PrevHash      string            `json:"prevHash"`
	Hash          string            `json:"hash"`
}

// StoredAuditEvent is an event as read back from storage, with the exact
// timestamp text that was hashed.
type StoredAuditEvent struct {
	AuditEvent
	OccurredAtText string
}

// AuditFilter selects and pages events, newest first.
type AuditFilter struct {
	Action string
	// TargetType and TargetID, when set, return only events about that target.
	TargetType string
	TargetID   string
	// PlanID, when set, returns only events whose details name that config plan.
	PlanID string
	// BeforeID returns only events with a smaller ID, for paging; 0 means no limit.
	BeforeID int64
	Limit    int
}

// AuditVerification is the result of walking a workspace's hash chain.
type AuditVerification struct {
	Valid  bool `json:"valid"`
	Events int  `json:"events"`
	// HeadHash is the hash of the newest event. Record it somewhere outside the
	// database (a ticket, a log line) to detect later truncation of the tail.
	HeadHash       string `json:"headHash"`
	FirstInvalidID int64  `json:"firstInvalidId,omitempty"`
	Reason         string `json:"reason,omitempty"`
	// Checkpoint is the newest prune checkpoint the walk started from; nil when
	// nothing was ever pruned. Events then counts only the retained events.
	Checkpoint *AuditCheckpoint `json:"checkpoint,omitempty"`
}

// AuditCheckpoint records one prune: the newest removed event and its hash. The
// first retained event must link to LastHash.
type AuditCheckpoint struct {
	ID            int64     `json:"id"`
	LastEventID   int64     `json:"lastEventId"`
	LastHash      string    `json:"lastHash"`
	EventsRemoved int       `json:"eventsRemoved"`
	ActorUserID   int       `json:"actorUserId,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

// AuditPruneRequest asks to remove a workspace's events with an ID below
// BeforeID. The caller proves it holds a verified archive of exactly that range
// by giving the hash of its newest event and the number of events; the store
// recomputes both and refuses on any difference.
type AuditPruneRequest struct {
	BeforeID        int64  `json:"beforeId"`
	ArchiveHeadHash string `json:"archiveHeadHash"`
	ArchiveCount    int    `json:"archiveCount"`
}

// ErrAuditArchiveMismatch means the archive the caller described is not the
// range the server would remove, so nothing was removed.
var ErrAuditArchiveMismatch = errors.New("the archive does not match the events to remove")

// PrunedAuditRemover deletes what a prune left behind.
type PrunedAuditRemover interface {
	// RemovePrunedAuditEvents deletes up to limit events that a prune already
	// removed from the chain, in any workspace, and returns how many. It decides
	// nothing: events above their workspace's checkpoint stay.
	RemovePrunedAuditEvents(ctx context.Context, limit int) (int, error)
}

// AuditStore reads audit events. Writing happens inside the stores' own
// transactions so an event can never exist without its change, or the reverse.
type AuditStore interface {
	ListAuditEvents(ctx context.Context, workspaceID WorkspaceID, filter AuditFilter) ([]AuditEvent, error)
	VerifyAuditChain(ctx context.Context, workspaceID WorkspaceID) (*AuditVerification, error)
	// PruneAudit removes the events below req.BeforeID behind a checkpoint and
	// records audit.pruned with it. It then deletes them in parts; what a stop
	// leaves is for PrunedAuditRemover. now bounds the age check.
	PruneAudit(ctx context.Context, workspaceID WorkspaceID, req AuditPruneRequest, now time.Time) (*AuditCheckpoint, error)
}

// DeniedAttempt describes one authorization denial to record. Target is the
// permission name, or "owner_only" / "human_session_required".
type DeniedAttempt struct {
	WorkspaceID WorkspaceID
	Target      string
	Method      string
	// Route is the route pattern, never the raw path or query.
	Route string
	Role  Role
	// Via is "session" or "api_token".
	Via string
	// Suppressed counts identical denials dropped since the last event.
	Suppressed int
}

// AuthzDenialStore appends an authz.denied event in its own transaction (a
// denial has no mutation to join). The actor comes from the context.
type AuthzDenialStore interface {
	RecordAuthzDenial(ctx context.Context, attempt DeniedAttempt) error
}

// AnchorGuard refuses an audit prune while the external anchor is stale.
type AnchorGuard interface {
	CheckAnchorFresh(ctx context.Context, workspaceID WorkspaceID) error
}

// AuditService exposes the audit trail to workspace owners.
type AuditService interface {
	List(ctx context.Context, principal Principal, filter AuditFilter) ([]AuditEvent, error)
	Verify(ctx context.Context, principal Principal) (*AuditVerification, error)
	Prune(ctx context.Context, principal Principal, req AuditPruneRequest) (*AuditCheckpoint, error)
}

// ValidateAuditPrune checks the shape of a prune request.
func ValidateAuditPrune(req AuditPruneRequest) error {
	if req.BeforeID < 2 {
		return fmt.Errorf("%w: beforeId must be a positive event ID above the first event", ErrInvalidInput)
	}
	if req.ArchiveCount < 1 {
		return fmt.Errorf("%w: archiveCount must be at least 1", ErrInvalidInput)
	}
	if len(req.ArchiveHeadHash) != 64 {
		return fmt.Errorf("%w: archiveHeadHash must be the 64-character hash of the newest archived event", ErrInvalidInput)
	}
	if _, err := hex.DecodeString(req.ArchiveHeadHash); err != nil {
		return fmt.Errorf("%w: archiveHeadHash must be hexadecimal", ErrInvalidInput)
	}
	return nil
}

// NormalizeAuditFilter applies defaults and bounds to a listing request.
func NormalizeAuditFilter(filter AuditFilter) (AuditFilter, error) {
	switch {
	case filter.Limit < 0 || filter.BeforeID < 0:
		return filter, fmt.Errorf("%w: limit and before_id must not be negative", ErrInvalidInput)
	case filter.Limit == 0:
		filter.Limit = DefaultAuditPageSize
	case filter.Limit > MaxAuditPageSize:
		filter.Limit = MaxAuditPageSize
	}
	filter.Action = strings.TrimSpace(filter.Action)
	if len(filter.Action) > 64 {
		return filter, fmt.Errorf("%w: action filter is too long", ErrInvalidInput)
	}
	if filter.PlanID != "" && !auditPlanID.MatchString(filter.PlanID) {
		return filter, fmt.Errorf("%w: invalid plan ID filter", ErrInvalidInput)
	}
	return filter, nil
}

// SanitizeAuditDetails returns a safe copy of details: bounded in size, with
// well-formed keys, control characters removed, and long values truncated. It
// is a safety net; callers must still never put secrets in details.
func SanitizeAuditDetails(details map[string]string) (map[string]string, error) {
	if len(details) > maxAuditDetails {
		return nil, fmt.Errorf("%w: an audit event may carry at most %d details", ErrInvalidInput, maxAuditDetails)
	}
	clean := make(map[string]string, len(details))
	for key, value := range details {
		if !auditDetailKey.MatchString(key) {
			return nil, fmt.Errorf("%w: invalid audit detail key %q", ErrInvalidInput, truncateForError(key))
		}
		value = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, value)
		if runes := []rune(value); len(runes) > MaxAuditDetailValue {
			value = string(runes[:MaxAuditDetailValue-1]) + "…"
		}
		clean[key] = value
	}
	return clean, nil
}

// ComputeAuditHash returns the chain hash of e given the previous event's hash
// and the exact timestamp text that is stored. Every field is length-prefixed
// so no two different events can produce the same input.
func ComputeAuditHash(prevHash, occurredAt string, e AuditEvent) string {
	digest := sha256.New()
	field := func(value string) {
		_, _ = digest.Write([]byte(strconv.Itoa(len(value)) + ":" + value + "|"))
	}
	field(prevHash)
	field(fmt.Sprint(e.WorkspaceID))
	field(occurredAt)
	field(fmt.Sprint(e.ActorUserID))
	field(e.ActorUsername)
	field(fmt.Sprint(e.ActorTokenID))
	field(e.RequestID)
	field(e.Source)
	field(e.Action)
	field(e.TargetType)
	field(e.TargetID)
	field(e.Outcome)
	keys := make([]string, 0, len(e.Details))
	for key := range e.Details {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	field(fmt.Sprint(len(keys)))
	for _, key := range keys {
		field(key)
		field(e.Details[key])
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// AuditChainVerifier checks a workspace's events in ascending ID order.
type AuditChainVerifier struct {
	prev   string
	result AuditVerification
	failed bool
}

// NewAuditChainVerifier starts at the genesis hash.
func NewAuditChainVerifier() *AuditChainVerifier {
	return NewAuditChainVerifierFrom(AuditGenesisHash)
}

// NewAuditChainVerifierFrom starts after a prune checkpoint: the first event
// must link to prevHash.
func NewAuditChainVerifierFrom(prevHash string) *AuditChainVerifier {
	return &AuditChainVerifier{prev: prevHash, result: AuditVerification{Valid: true, HeadHash: prevHash}}
}

// Add checks the next event and reports whether the chain is still intact.
// After the first failure it ignores further events.
func (v *AuditChainVerifier) Add(stored StoredAuditEvent) bool {
	if v.failed {
		return false
	}
	fail := func(reason string) bool {
		v.failed = true
		v.result.Valid = false
		v.result.FirstInvalidID = stored.ID
		v.result.Reason = reason
		return false
	}
	if stored.PrevHash != v.prev {
		return fail("the event does not link to the previous event (an event was removed, inserted, or reordered)")
	}
	if ComputeAuditHash(stored.PrevHash, stored.OccurredAtText, stored.AuditEvent) != stored.Hash {
		return fail("the event's contents do not match its hash (the event was modified)")
	}
	v.prev = stored.Hash
	v.result.Events++
	v.result.HeadHash = stored.Hash
	return true
}

// Result returns the verification outcome so far.
func (v *AuditChainVerifier) Result() AuditVerification { return v.result }
