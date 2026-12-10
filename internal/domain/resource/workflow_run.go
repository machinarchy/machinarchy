package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// A workflow run takes batches of Hosts through the steps of one workflow
// version (ADR-088 §4–§8). It changes nothing by itself: Hosts change only
// through the Operations created when a step starts.

var (
	ErrWorkflowRunNotFound = errors.New("workflow run not found")
	// ErrWorkflowRunRefused is a change the run's current state, or what holds
	// around it now, does not allow.
	ErrWorkflowRunRefused = errors.New("the workflow run does not allow this now")
	// ErrWorkflowHostBusy refuses a run of a Host that is in an unfinished one.
	ErrWorkflowHostBusy = errors.New("a host is already part of an unfinished workflow run")
)

// WorkflowRunLifetime is how long after creation a run may start steps, paused
// or not.
const WorkflowRunLifetime = 24 * time.Hour

// WorkflowStepGrace is how long after a step's timeout a Host without a result
// counts as failed (ADR-088 §7).
const WorkflowStepGrace = 5 * time.Minute

// MaxWorkflowRunHosts bounds the Hosts of one run.
const MaxWorkflowRunHosts = 1000

// WorkflowRunOwnerKind marks the Operations of a run's steps, so that a
// finished one wakes the run's controller.
const WorkflowRunOwnerKind = "workflow_run"

// WorkflowRunState is where a run is.
type WorkflowRunState string

const (
	WorkflowRunPendingApproval WorkflowRunState = "pending_approval"
	WorkflowRunRunning         WorkflowRunState = "running"
	WorkflowRunPaused          WorkflowRunState = "paused"
	WorkflowRunCompleted       WorkflowRunState = "completed"
	WorkflowRunAborted         WorkflowRunState = "aborted"
)

// Final reports a state a run never leaves.
func (s WorkflowRunState) Final() bool {
	return s == WorkflowRunCompleted || s == WorkflowRunAborted
}

// WorkflowHostState is where one Host of a run is.
type WorkflowHostState string

const (
	// WorkflowHostPending: it has steps left to take.
	WorkflowHostPending WorkflowHostState = "pending"
	// WorkflowHostSucceeded: every step succeeded.
	WorkflowHostSucceeded WorkflowHostState = "succeeded"
	// WorkflowHostFailed: it takes no further step.
	WorkflowHostFailed WorkflowHostState = "failed"
)

// WorkflowRunHost is one Host of a run. Batch and Target are fixed when the run
// is created.
type WorkflowRunHost struct {
	// Batch counts from 1.
	Batch      int                 `json:"batch"`
	Target     OperationTargetSpec `json:"target"`
	State      WorkflowHostState   `json:"state"`
	ErrorClass string              `json:"errorClass,omitempty"`
}

// WorkflowResultState is where one step is on one Host.
type WorkflowResultState string

const (
	WorkflowStepRunning   WorkflowResultState = "running"
	WorkflowStepSucceeded WorkflowResultState = "succeeded"
	WorkflowStepFailed    WorkflowResultState = "failed"
	// WorkflowStepSkipped: the step's condition did not hold for the Host, and
	// nothing was sent. It is not a failure.
	WorkflowStepSkipped WorkflowResultState = "skipped"
)

// WorkflowSkipConditionFalse is why a skipped step was not taken.
const WorkflowSkipConditionFalse = "condition_false"

// WorkflowStepResult is one started or skipped step on one Host.
type WorkflowStepResult struct {
	// Step is the position of the step in the version, stages flattened, from 0.
	Step   int                 `json:"step"`
	StepID string              `json:"stepId"`
	HostID ID                  `json:"hostId"`
	State  WorkflowResultState `json:"state"`
	// ErrorClass says why a step failed or was skipped.
	ErrorClass  string    `json:"errorClass,omitempty"`
	OperationID ID        `json:"operationId"`
	StartedAt   time.Time `json:"startedAt"`
	// DueAt is when a Host without a result counts as failed.
	DueAt      time.Time  `json:"dueAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// WorkflowStepApproval is the decision an approval step asked for.
type WorkflowStepApproval struct {
	StepID   string            `json:"stepId"`
	Approval OperationApproval `json:"approval"`
}

// WorkflowPlanReference names a plan the caller reviewed, by its ID and hash.
type WorkflowPlanReference struct {
	PlanID ID     `json:"planId"`
	Hash   string `json:"hash"`
}

// WorkflowRunPlan is the reviewed plan one apply or health_check step acts on.
// It is fixed when the run is created, and the run's approval covers it.
type WorkflowRunPlan struct {
	StepID string `json:"stepId"`
	// Apply is true for an apply step, false for a health_check step.
	Apply             bool   `json:"apply"`
	AssignmentID      ID     `json:"assignmentId"`
	AssignmentVersion uint64 `json:"assignmentVersion"`
	PlanID            ID     `json:"planId"`
	Hash              string `json:"hash"`
	// Changes are the items an apply step sends to each Host, with the
	// fingerprints the plan saw. A Host without one has nothing to change.
	Changes map[ID][]ConfigRolloutItem `json:"changes,omitempty"`
}

// Plan returns the plan of a step, nil for a step that has none.
func (r *WorkflowRun) Plan(stepID string) *WorkflowRunPlan {
	for i := range r.Plans {
		if r.Plans[i].StepID == stepID {
			return &r.Plans[i]
		}
	}
	return nil
}

// WorkflowRunSettings say which version runs on which Hosts, and how. Exactly
// one of HostIDs and Targets names the Hosts.
type WorkflowRunSettings struct {
	// Version of the workflow; 0 means the latest.
	Version uint64             `json:"version,omitempty"`
	HostIDs []ID               `json:"hostIds,omitempty"`
	Targets *domain.TargetRule `json:"targets,omitempty"`
	// BatchSize is how many Hosts take the steps together.
	BatchSize int `json:"batchSize"`
	// FailureThreshold is how many failed Hosts pause the run; 0 means 1.
	FailureThreshold int `json:"failureThreshold,omitempty"`
	// Plans has one reviewed plan for each assignment that an apply or
	// health_check step names.
	Plans []WorkflowPlanReference `json:"plans,omitempty"`
}

// WorkflowRun is the stored state of a run.
type WorkflowRun struct {
	ID          ID     `json:"id"`
	WorkspaceID int    `json:"workspaceId"`
	WorkflowID  ID     `json:"workflowId"`
	Version     uint64 `json:"workflowVersion"`
	// DocumentSHA256 is the digest of the version the run was created with.
	DocumentSHA256 string           `json:"-"`
	State          WorkflowRunState `json:"state"`
	// Reason says why the run is paused or aborted, or which step waits for
	// approval.
	Reason           string `json:"reason,omitempty"`
	BatchSize        int    `json:"batchSize"`
	FailureThreshold int    `json:"failureThreshold"`
	// Targets is the rule the Hosts were chosen by, nil when they were named.
	Targets *domain.TargetRule `json:"targets,omitempty"`
	// Batch is the current batch, 0 before the first, and Step the position of
	// the step it is at, the first one of a parallel stage.
	Batch int `json:"batch"`
	Step  int `json:"step"`
	// Failures counts failed Hosts since creation or the last resume;
	// TotalFailures never restarts.
	Failures      int `json:"failures"`
	TotalFailures int `json:"totalFailures"`
	// Actor is whoever created or last resumed the run, and
	// ConfirmedEnvironments the protected environments they confirmed.
	Actor                 ActorRef `json:"actor"`
	ConfirmedEnvironments []string `json:"confirmedEnvironments,omitempty"`
	// Approval is set for a run that needed approval before its first step.
	Approval *OperationApproval `json:"approval,omitempty"`
	// StepApprovals are what approval steps asked for, in the order asked.
	StepApprovals []WorkflowStepApproval `json:"stepApprovals,omitempty"`
	// Plans are those of the apply and health_check steps.
	Plans []WorkflowRunPlan `json:"plans,omitempty"`
	// CheckAt is when the health_check step the run is at observes, nil unless
	// the run waits for that.
	CheckAt         *time.Time `json:"checkAt,omitempty"`
	CreatedByUserID int        `json:"createdByUserId"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	ExpiresAt       time.Time  `json:"expiresAt"`
	// Revision orders the writes of a run.
	Revision uint64 `json:"revision"`
	// Hosts are in batch order.
	Hosts []WorkflowRunHost `json:"hosts"`
	// Results are ordered by step, then by Host.
	Results []WorkflowStepResult `json:"results,omitempty"`
}

// NewWorkflowRun builds a running run of targets, cut into batches in order.
func NewWorkflowRun(version *WorkflowVersion, targets []OperationTargetSpec, settings WorkflowRunSettings,
	actor ActorRef, confirmedEnvironments []string, now time.Time) (*WorkflowRun, error) {
	if settings.FailureThreshold == 0 {
		settings.FailureThreshold = 1
	}
	switch {
	case version == nil:
		return nil, fmt.Errorf("%w: a run needs a workflow version", ErrInvalidResource)
	case len(targets) == 0 || len(targets) > MaxWorkflowRunHosts:
		return nil, fmt.Errorf("%w: a run has 1 to %d Hosts", domain.ErrInvalidInput, MaxWorkflowRunHosts)
	case settings.BatchSize < 1 || settings.BatchSize > min(len(targets), MaxOperationTargets):
		return nil, fmt.Errorf("%w: batchSize is 1 to %d", domain.ErrInvalidInput, min(len(targets), MaxOperationTargets))
	case settings.FailureThreshold < 1 || settings.FailureThreshold > len(targets):
		return nil, fmt.Errorf("%w: failureThreshold is 1 to %d, the number of Hosts", domain.ErrInvalidInput, len(targets))
	}
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	hosts := make([]WorkflowRunHost, len(targets))
	for i, target := range targets {
		hosts[i] = WorkflowRunHost{Batch: i/settings.BatchSize + 1, Target: target, State: WorkflowHostPending}
	}
	now = now.UTC()
	return &WorkflowRun{ID: id, WorkspaceID: version.WorkspaceID, WorkflowID: version.WorkflowID, Version: version.Number,
		DocumentSHA256: version.SHA256, State: WorkflowRunRunning, BatchSize: settings.BatchSize,
		FailureThreshold: settings.FailureThreshold, Targets: settings.Targets, Actor: actor, CreatedByUserID: actor.UserID,
		ConfirmedEnvironments: slices.Clone(confirmedEnvironments), CreatedAt: now, UpdatedAt: now,
		ExpiresAt: now.Add(WorkflowRunLifetime), Revision: 1, Hosts: hosts}, nil
}

// Validate checks that a run is well formed.
func (r *WorkflowRun) Validate() error {
	invalid := func(what string) error { return fmt.Errorf("%w: workflow run %s", ErrInvalidResource, what) }
	if r == nil || r.ID.Validate() != nil || r.WorkspaceID <= 0 || r.WorkflowID.Validate() != nil || r.Version == 0 ||
		r.DocumentSHA256 == "" || r.Revision == 0 || r.CreatedAt.IsZero() || r.ExpiresAt.IsZero() || len(r.Hosts) == 0 {
		return invalid("is incomplete")
	}
	switch r.State {
	case WorkflowRunPendingApproval, WorkflowRunRunning, WorkflowRunPaused, WorkflowRunCompleted, WorkflowRunAborted:
	default:
		return invalid("has an unknown state")
	}
	if r.BatchSize < 1 || r.FailureThreshold < 1 || r.Batch < 0 || r.Batch > r.LastBatch() || r.Step < 0 ||
		r.Failures < 0 || r.TotalFailures < r.Failures {
		return invalid("settings or counts are out of bounds")
	}
	seen := make(map[ID]bool, len(r.Hosts))
	for i, host := range r.Hosts {
		if host.Batch != i/r.BatchSize+1 || host.Target.HostID.Validate() != nil || seen[host.Target.HostID] {
			return invalid("has an invalid Host")
		}
		seen[host.Target.HostID] = true
	}
	return nil
}

// LastBatch is the number of the last batch.
func (r *WorkflowRun) LastBatch() int { return r.Hosts[len(r.Hosts)-1].Batch }

// Pending returns the positions of the Hosts of the current batch that still
// have steps to take.
func (r *WorkflowRun) Pending() []int {
	var pending []int
	for i, host := range r.Hosts {
		if host.Batch == r.Batch && host.State == WorkflowHostPending {
			pending = append(pending, i)
		}
	}
	return pending
}

// Unreported reports whether a started step has no result yet.
func (r *WorkflowRun) Unreported() bool {
	return slices.ContainsFunc(r.Results, func(s WorkflowStepResult) bool { return s.State == WorkflowStepRunning })
}

// Started reports whether the steps at positions Step to Step+n-1 were started,
// or skipped, for the current batch.
func (r *WorkflowRun) Started(n int) bool {
	return slices.ContainsFunc(r.Results, func(s WorkflowStepResult) bool {
		return s.Step >= r.Step && s.Step < r.Step+n && slices.ContainsFunc(r.Hosts, func(h WorkflowRunHost) bool {
			return h.Batch == r.Batch && h.Target.HostID == s.HostID
		})
	})
}

// Fail marks a Host failed and counts it.
func (r *WorkflowRun) Fail(host int, class string) {
	r.Hosts[host].State, r.Hosts[host].ErrorClass = WorkflowHostFailed, class
	r.Failures++
	r.TotalFailures++
}

// RequireApproval holds a new run until someone else decides, at the latest at
// expires.
func (r *WorkflowRun) RequireApproval(expires time.Time) error {
	if r == nil || r.State != WorkflowRunRunning || r.Approval != nil || r.Batch != 0 || expires.IsZero() {
		return ErrInvalidTransition
	}
	r.State = WorkflowRunPendingApproval
	r.Approval = &OperationApproval{ExpiresAt: expires.UTC()}
	return nil
}

// StepApproval returns what the approval step asked for, nil if it has not.
func (r *WorkflowRun) StepApproval(stepID string) *OperationApproval {
	for i := range r.StepApprovals {
		if r.StepApprovals[i].StepID == stepID {
			return &r.StepApprovals[i].Approval
		}
	}
	return nil
}

// WaitingApproval returns the undecided approval a run in pending_approval
// waits for, and its step, "" for the approval before the first step.
func (r *WorkflowRun) WaitingApproval() (*OperationApproval, string) {
	if r.State != WorkflowRunPendingApproval {
		return nil, ""
	}
	if r.Approval != nil && r.Approval.Decision == "" {
		return r.Approval, ""
	}
	for i := range r.StepApprovals {
		if r.StepApprovals[i].Approval.Decision == "" {
			return &r.StepApprovals[i].Approval, r.StepApprovals[i].StepID
		}
	}
	return nil, ""
}

// Steps are the steps of every stage, in order.
func (d WorkflowDocument) Steps() []WorkflowStep {
	var steps []WorkflowStep
	for _, stage := range d.Stages {
		steps = append(steps, stage.Steps...)
	}
	return steps
}

// Together returns the steps that start together at position: every step of a
// parallel stage, which position is the first of, or else the one step there. It
// is empty past the last step.
func (d WorkflowDocument) Together(position int) []WorkflowStep {
	for _, stage := range d.Stages {
		if position < len(stage.Steps) {
			if stage.Parallel {
				return stage.Steps[position:]
			}
			return stage.Steps[position : position+1]
		}
		position -= len(stage.Steps)
	}
	return nil
}

// Runnable refuses what this server cannot run yet: a failed step only stops.
// Two apply steps of one assignment are refused too: the second would send
// changes planned before the first made them.
func (d WorkflowDocument) Runnable() error {
	refuse := func(what string) error {
		return fmt.Errorf("%w: this server cannot run a workflow with %s yet", domain.ErrInvalidInput, what)
	}
	applied := map[string]bool{}
	for _, stage := range d.Stages {
		for _, step := range stage.Steps {
			switch {
			case step.Kind == StepApply && applied[step.Assignment]:
				return refuse("two apply steps of one assignment")
			case step.Compensate != nil || step.OnFailure == OnFailureCompensate:
				return refuse("compensation")
			case step.Kind == StepApply:
				applied[step.Assignment] = true
			}
		}
	}
	return nil
}

// Execution is what a run or capability step executes; false for other kinds.
func (s WorkflowStep) Execution() (TaskSpec, bool) { return s.task() }

// WorkflowRunKey names a run across workspaces.
type WorkflowRunKey struct {
	WorkspaceID int
	ID          ID
}

// WorkflowRunRepository stores runs. Every change of state, and every batch
// start, is audited.
type WorkflowRunRepository interface {
	// CreateWorkflowRun stores a new run with nothing started. It refuses with
	// ErrWorkflowHostBusy when a Host is in an unfinished run, with ErrConflict
	// when an assignment is no longer as planned, and with
	// ErrConfigApplyInProgress while an assignment an apply step names has an
	// unfinished apply, rollout or run.
	CreateWorkflowRun(ctx context.Context, run *WorkflowRun) error
	GetWorkflowRun(ctx context.Context, workspaceID int, id ID) (*WorkflowRun, error)
	// ListActiveWorkflowRunKeys pages through the runs that are not final or
	// still await a result.
	ListActiveWorkflowRunKeys(ctx context.Context, after WorkflowRunKey, limit int) ([]WorkflowRunKey, error)
	// CommitWorkflowRun writes run if it is still at run.Revision, and
	// advances that. The Operations of a step that starts are stored in the
	// same transaction, which requires the stored run to be running and the
	// assignment of an apply or health_check step to be as planned. It returns
	// ErrConflict, writing nothing, otherwise.
	CommitWorkflowRun(ctx context.Context, run *WorkflowRun, operations []*Operation) error
}
