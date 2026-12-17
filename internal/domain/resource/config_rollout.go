package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// A rollout is an apply released in batches that pause on failures (ADR-085).
// It changes nothing by itself: Hosts change only through the config.apply
// Operations created when a batch is released.

var (
	ErrConfigRolloutNotFound = errors.New("config rollout not found")
	// ErrConfigRolloutInProgress refuses another apply or rollout of an
	// assignment while a rollout of it is neither completed nor aborted. It is
	// also an ErrConfigApplyInProgress.
	ErrConfigRolloutInProgress = fmt.Errorf("a rollout of this config assignment is not finished: %w", ErrConfigApplyInProgress)
	// ErrConfigRolloutRefused is a change the rollout's current state, or what
	// holds around it now, does not allow.
	ErrConfigRolloutRefused = errors.New("the rollout does not allow this now")
)

// ConfigRolloutLifetime is how long after creation a rollout may release
// batches, paused or not (ADR-085 §4).
const ConfigRolloutLifetime = 24 * time.Hour

// ConfigRolloutState is where a rollout is (ADR-085 §4).
type ConfigRolloutState string

const (
	RolloutPendingApproval ConfigRolloutState = "pending_approval"
	RolloutRunning         ConfigRolloutState = "running"
	RolloutPaused          ConfigRolloutState = "paused"
	RolloutCompleted       ConfigRolloutState = "completed"
	RolloutAborted         ConfigRolloutState = "aborted"
)

// Final reports a state a rollout never leaves.
func (s ConfigRolloutState) Final() bool { return s == RolloutCompleted || s == RolloutAborted }

// RolloutOwnerKind marks the Operations of a rollout's batches, so that a
// finished one wakes the rollout's controller.
const RolloutOwnerKind = "config_rollout"

// ConfigRolloutKey names a rollout across workspaces.
type ConfigRolloutKey struct {
	WorkspaceID domain.WorkspaceID
	ID          ID
}

// ConfigRolloutHostState is where one Host of a rollout is.
type ConfigRolloutHostState string

const (
	// RolloutHostPending: its batch was not released.
	RolloutHostPending ConfigRolloutHostState = "pending"
	// RolloutHostReleased: its Operation exists and has not reported on it.
	RolloutHostReleased  ConfigRolloutHostState = "released"
	RolloutHostSucceeded ConfigRolloutHostState = "succeeded"
	RolloutHostFailed    ConfigRolloutHostState = "failed"
)

// ConfigRolloutSettings are the settings of a rollout request, all counts of
// Hosts. A zero FailureThreshold means 1, a zero CanarySize no canary.
type ConfigRolloutSettings struct {
	BatchSize        int `json:"batchSize"`
	FailureThreshold int `json:"failureThreshold,omitempty"`
	// CanarySize makes the first batch a canary of this many Hosts, which must
	// all succeed (ADR-086 §2).
	CanarySize int `json:"canarySize,omitempty"`
	// HealthGate, if set, checks each batch but the last before the next is
	// released (ADR-086 §3).
	HealthGate *ConfigRolloutHealthGate `json:"healthGate,omitempty"`
}

// ConfigRolloutItem is one item a rollout applies to a Host, with the
// fingerprint the plan saw.
type ConfigRolloutItem struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
}

// ConfigRolloutHost is one Host to change. Batch, Target and Items are fixed
// when the rollout is created.
type ConfigRolloutHost struct {
	// Batch counts from 1.
	Batch      int                    `json:"batch"`
	Target     OperationTargetSpec    `json:"target"`
	Items      []ConfigRolloutItem    `json:"items"`
	State      ConfigRolloutHostState `json:"state"`
	ErrorClass string                 `json:"errorClass,omitempty"`
	// OperationID applies the Host. Empty until released, and for a Host
	// refused at release.
	OperationID ID `json:"operationId,omitempty"`
}

// ConfigRollout is the stored state of a rollout.
type ConfigRollout struct {
	ID           ID                 `json:"id"`
	WorkspaceID  domain.WorkspaceID `json:"workspaceId"`
	AssignmentID ID                 `json:"assignmentId"`
	PlanID       ID                 `json:"planId"`
	State        ConfigRolloutState `json:"state"`
	// Reason says why the rollout is paused or aborted, or waits for a second
	// approval.
	Reason           string `json:"reason,omitempty"`
	BatchSize        int    `json:"batchSize"`
	FailureThreshold int    `json:"failureThreshold"`
	// CanarySize is the size of batch 1 when it is a canary, else 0.
	CanarySize int `json:"canarySize,omitempty"`
	// HealthGate is set when batches are checked; Gates holds their state, in
	// batch order.
	HealthGate *ConfigRolloutHealthGate `json:"healthGate,omitempty"`
	Gates      []ConfigRolloutGate      `json:"gates,omitempty"`
	// ReleasedBatch is the number of the last batch released, 0 before the first.
	ReleasedBatch int `json:"releasedBatch"`
	// Failures counts failed Hosts since creation or the last resume;
	// TotalFailures never restarts.
	Failures      int `json:"failures"`
	TotalFailures int `json:"totalFailures"`
	// Actor is whoever started or last resumed the rollout, and
	// ConfirmedEnvironments the protected environments they confirmed.
	Actor                 ActorRef `json:"actor"`
	ConfirmedEnvironments []string `json:"confirmedEnvironments,omitempty"`
	// Approval is set for a rollout that needed approval (ADR-085 §5).
	Approval *OperationApproval `json:"approval,omitempty"`
	// TwoStages is set when Approval covers only the canary and the other Hosts
	// need SecondApproval, which is nil until it is asked for (ADR-087).
	TwoStages      bool               `json:"twoStages,omitempty"`
	SecondApproval *OperationApproval `json:"secondApproval,omitempty"`
	// CreatedByUserID is whoever started the rollout; 0 for one stored before
	// ADR-087.
	CreatedByUserID int       `json:"createdByUserId,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	ExpiresAt       time.Time `json:"expiresAt"`
	Version         uint64    `json:"version"`
	// Hosts are in plan order, so batch numbers never decrease.
	Hosts []ConfigRolloutHost `json:"hosts"`
}

// NewConfigRollout builds a running rollout of the Hosts in changes, cut into
// batches in plan order. It refuses an assignment in enforce mode (ADR-085 §6).
func NewConfigRollout(assignment *ConfigAssignment, plan *ConfigPlan, changes map[ID][]ConfigRolloutItem,
	settings ConfigRolloutSettings, actor ActorRef, confirmedEnvironments []string, now time.Time) (*ConfigRollout, error) {
	if assignment == nil || plan == nil || assignment.ID != plan.AssignmentID || assignment.WorkspaceID != plan.WorkspaceID {
		return nil, fmt.Errorf("%w: a rollout needs a plan and its assignment", ErrInvalidResource)
	}
	if assignment.ResourceVersion != plan.AssignmentVersion {
		return nil, ErrConflict
	}
	if assignment.Mode == ModeEnforce {
		return nil, fmt.Errorf("%w: an assignment in enforce mode cannot be rolled out", domain.ErrInvalidInput)
	}
	if settings.FailureThreshold == 0 {
		settings.FailureThreshold = 1
	}
	switch {
	case len(changes) == 0:
		return nil, fmt.Errorf("%w: a rollout needs a Host to change", domain.ErrInvalidInput)
	case settings.BatchSize < 1 || settings.BatchSize > len(changes):
		return nil, fmt.Errorf("%w: batchSize is 1 to %d, the number of Hosts to change", domain.ErrInvalidInput, len(changes))
	case settings.FailureThreshold < 1 || settings.FailureThreshold > len(changes):
		return nil, fmt.Errorf("%w: failureThreshold is 1 to %d, the number of Hosts to change", domain.ErrInvalidInput, len(changes))
	case settings.CanarySize < 0 || settings.CanarySize >= len(changes):
		return nil, fmt.Errorf("%w: canarySize is at least 1 and less than %d, the number of Hosts to change", domain.ErrInvalidInput, len(changes))
	case assignment.ExceedsBatchLimit(settings.BatchSize):
		return nil, fmt.Errorf("%w: batchSize is more than the assignment's maxBatchSize %d", domain.ErrInvalidInput, assignment.MaxBatchSize)
	case assignment.ExceedsBatchLimit(settings.CanarySize):
		return nil, fmt.Errorf("%w: canarySize is more than the assignment's maxBatchSize %d", domain.ErrInvalidInput, assignment.MaxBatchSize)
	}
	hosts := make([]ConfigRolloutHost, 0, len(changes))
	for _, planned := range plan.Hosts {
		items := changes[planned.Target.HostID]
		if len(items) == 0 {
			continue
		}
		hosts = append(hosts, ConfigRolloutHost{Batch: rolloutBatch(len(hosts), settings.CanarySize, settings.BatchSize), Target: planned.Target,
			Items: slices.Clone(items), State: RolloutHostPending})
	}
	if len(hosts) != len(changes) {
		return nil, fmt.Errorf("%w: a rollout changes only Hosts of its plan, each with an item", ErrInvalidResource)
	}
	gate, err := newRolloutHealthGate(settings.HealthGate, hosts[len(hosts)-1].Batch)
	if err != nil {
		return nil, err
	}
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	now = now.UTC()
	return &ConfigRollout{ID: id, WorkspaceID: plan.WorkspaceID, AssignmentID: plan.AssignmentID, PlanID: plan.ID,
		State: RolloutRunning, BatchSize: settings.BatchSize, FailureThreshold: settings.FailureThreshold, CanarySize: settings.CanarySize, HealthGate: gate,
		Actor: actor, CreatedByUserID: actor.UserID, ConfirmedEnvironments: slices.Clone(confirmedEnvironments),
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(ConfigRolloutLifetime), Version: 1, Hosts: hosts}, nil
}

// rolloutBatch is the batch of the Host at position i in plan order: the canary,
// if any, is batch 1, and the rest are cut by batchSize.
func rolloutBatch(i, canarySize, batchSize int) int {
	switch {
	case canarySize == 0:
		return i/batchSize + 1
	case i < canarySize:
		return 1
	}
	return (i-canarySize)/batchSize + 2
}

// RequireApproval holds a new rollout until someone else decides, at the latest
// at expires. With a canary, that decision covers the canary alone.
func (r *ConfigRollout) RequireApproval(expires time.Time) error {
	if r == nil || r.State != RolloutRunning || r.Approval != nil || r.ReleasedBatch != 0 || expires.IsZero() {
		return ErrInvalidTransition
	}
	r.State = RolloutPendingApproval
	r.Approval = &OperationApproval{ExpiresAt: expires.UTC()}
	r.TwoStages = r.CanarySize > 0
	return nil
}

// Validate checks that a rollout is well formed.
func (r *ConfigRollout) Validate() error {
	invalid := func(what string) error { return fmt.Errorf("%w: config rollout %s", ErrInvalidResource, what) }
	if r == nil || r.ID.Validate() != nil || r.WorkspaceID <= 0 || r.AssignmentID.Validate() != nil || r.PlanID.Validate() != nil ||
		r.Version == 0 || r.CreatedAt.IsZero() || r.ExpiresAt.IsZero() || len(r.Hosts) == 0 {
		return invalid("is incomplete")
	}
	switch r.State {
	case RolloutPendingApproval, RolloutRunning, RolloutPaused, RolloutCompleted, RolloutAborted:
	default:
		return invalid("has an unknown state")
	}
	if r.BatchSize < 1 || r.BatchSize > len(r.Hosts) || r.FailureThreshold < 1 || r.FailureThreshold > len(r.Hosts) ||
		r.CanarySize < 0 || r.CanarySize >= len(r.Hosts) {
		return invalid("settings are out of bounds")
	}
	if r.ReleasedBatch < 0 || r.ReleasedBatch > r.Hosts[len(r.Hosts)-1].Batch || r.Failures < 0 || r.TotalFailures < r.Failures {
		return invalid("counts are out of bounds")
	}
	seen := make(map[ID]bool, len(r.Hosts))
	for i, host := range r.Hosts {
		if host.Batch != rolloutBatch(i, r.CanarySize, r.BatchSize) {
			return invalid("batches do not follow the settings")
		}
		if host.Target.HostID.Validate() != nil || seen[host.Target.HostID] || len(host.Items) == 0 {
			return invalid("has an invalid Host")
		}
		seen[host.Target.HostID] = true
		switch host.State {
		case RolloutHostPending, RolloutHostReleased, RolloutHostSucceeded, RolloutHostFailed:
		default:
			return invalid("has a Host in an unknown state")
		}
	}
	if r.TwoStages && (r.CanarySize == 0 || r.Approval == nil) || !r.TwoStages && r.SecondApproval != nil {
		return invalid("has an invalid approval stage")
	}
	if !r.validGates() {
		return invalid("has an invalid health gate")
	}
	return nil
}

// Unreported reports whether a released Host has no result yet.
func (r *ConfigRollout) Unreported() bool {
	return slices.ContainsFunc(r.Hosts, func(h ConfigRolloutHost) bool { return h.State == RolloutHostReleased })
}

// CanaryFailures counts the failed Hosts of the canary, 0 without one. It is
// read from the Hosts, so no resume resets it.
func (r *ConfigRollout) CanaryFailures() int {
	failed := 0
	for _, host := range r.Hosts[:r.CanarySize] {
		if host.State == RolloutHostFailed {
			failed++
		}
	}
	return failed
}

// Fail marks a Host failed and counts it (ADR-085 §3).
func (r *ConfigRollout) Fail(host int, class string) {
	r.Hosts[host].State, r.Hosts[host].ErrorClass = RolloutHostFailed, class
	r.Failures++
	r.TotalFailures++
}

// ConfigRolloutBatchState says how far one batch is.
type ConfigRolloutBatchState string

const (
	RolloutBatchPending ConfigRolloutBatchState = "pending"
	RolloutBatchRunning ConfigRolloutBatchState = "running"
	// RolloutBatchFinished: every Host of it succeeded or failed.
	RolloutBatchFinished ConfigRolloutBatchState = "finished"
)

// ConfigRolloutBatch sums up one batch.
type ConfigRolloutBatch struct {
	Number    int                     `json:"number"`
	State     ConfigRolloutBatchState `json:"state"`
	Hosts     int                     `json:"hosts"`
	Succeeded int                     `json:"succeeded"`
	Failed    int                     `json:"failed"`
	// Gate is the health gate after the batch, once it has started.
	Gate *ConfigRolloutGate `json:"gate,omitempty"`
}

// Batches sums up every batch from the states of its Hosts.
func (r *ConfigRollout) Batches() []ConfigRolloutBatch {
	var batches []ConfigRolloutBatch
	for _, host := range r.Hosts {
		if len(batches) == 0 || batches[len(batches)-1].Number != host.Batch {
			batches = append(batches, ConfigRolloutBatch{Number: host.Batch})
		}
		batch := &batches[len(batches)-1]
		batch.Hosts++
		switch host.State { //nolint:exhaustive // only finished Hosts are tallied
		case RolloutHostSucceeded:
			batch.Succeeded++
		case RolloutHostFailed:
			batch.Failed++
		}
	}
	for i := range batches {
		batch := &batches[i]
		batch.Gate = r.Gate(batch.Number)
		switch {
		case batch.Succeeded+batch.Failed == batch.Hosts:
			batch.State = RolloutBatchFinished
		case batch.Number <= r.ReleasedBatch:
			batch.State = RolloutBatchRunning
		default:
			batch.State = RolloutBatchPending
		}
	}
	return batches
}

// Valid reports whether s is one of the states a rollout can be in.
func (s ConfigRolloutState) Valid() bool {
	switch s {
	case RolloutPendingApproval, RolloutRunning, RolloutPaused, RolloutCompleted, RolloutAborted:
		return true
	}
	return false
}

// ConfigRolloutListFilter selects rollouts of one workspace, newest first.
// Zero values mean "no filter".
type ConfigRolloutListFilter struct {
	WorkspaceID domain.WorkspaceID
	State       ConfigRolloutState
	// After is the nextCursor of the previous page.
	After string
	Limit int
}

// ConfigRolloutSummary is a rollout in a list. It names no Host: read the
// rollout for its batches and Hosts.
type ConfigRolloutSummary struct {
	ID           ID                 `json:"id"`
	AssignmentID ID                 `json:"assignmentId"`
	PlanID       ID                 `json:"planId"`
	State        ConfigRolloutState `json:"state" swaggertype:"string" enums:"pending_approval,running,paused,completed,aborted"`
	Reason       string             `json:"reason,omitempty"`
	// Hosts is how many Hosts the whole rollout covers.
	Hosts         int      `json:"hosts"`
	ReleasedBatch int      `json:"releasedBatch"`
	TotalFailures int      `json:"totalFailures"`
	CanarySize    int      `json:"canarySize,omitempty"`
	Actor         ActorRef `json:"actor"`
	// Approval, TwoStages and SecondApproval say which approval stage waits.
	Approval       *OperationApproval `json:"approval,omitempty"`
	TwoStages      bool               `json:"twoStages,omitempty"`
	SecondApproval *OperationApproval `json:"secondApproval,omitempty"`
	CreatedAt      time.Time          `json:"createdAt"`
	UpdatedAt      time.Time          `json:"updatedAt"`
	ExpiresAt      time.Time          `json:"expiresAt"`
	// Cursor resumes a listing after this rollout.
	Cursor string `json:"-"`
}

// ConfigRolloutRepository stores rollouts.
type ConfigRolloutRepository interface {
	// CreateConfigRollout stores a new rollout of plan with nothing released. It
	// refuses with ErrConflict when the assignment is no longer at the planned
	// resource version, with ErrConfigRolloutInProgress while another rollout of
	// the assignment is unfinished, and with ErrConfigApplyInProgress while an
	// apply of it is.
	CreateConfigRollout(ctx context.Context, plan *ConfigPlan, rollout *ConfigRollout) error
	GetConfigRollout(ctx context.Context, workspaceID domain.WorkspaceID, id ID) (*ConfigRollout, error)
	// ListConfigRollouts returns one page of summaries, newest first. A bad
	// cursor is ErrInvalidResource.
	ListConfigRollouts(ctx context.Context, filter ConfigRolloutListFilter) ([]ConfigRolloutSummary, error)
	// ListActiveConfigRolloutKeys pages through the rollouts that are not final
	// or still await a released Host's result.
	ListActiveConfigRolloutKeys(ctx context.Context, after ConfigRolloutKey, limit int) ([]ConfigRolloutKey, error)
	// CommitConfigRollout writes the state, counts and Host results of rollout
	// if it is still at rollout.Version, and advances that version. Releasing
	// the next batch also stores its Operations in the same transaction, and
	// requires the stored rollout to be running, the assignment to be at
	// assignmentVersion and, with a health gate, the previous batch's gate to
	// have passed. Starting a gate's check stores its Operations the same way.
	// It returns ErrConflict, writing nothing, otherwise. The Config Policy
	// decisions that allowed a release are stored with it.
	CommitConfigRollout(ctx context.Context, rollout *ConfigRollout, assignmentVersion uint64, operations []*Operation,
		decisions ...*ConfigPolicyDecision) error
}
