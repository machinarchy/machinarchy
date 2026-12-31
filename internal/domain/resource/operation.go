package resource

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type OperationState string

const (
	// OperationPendingApproval waits for an owner other than the initiator (ADR-066).
	OperationPendingApproval    OperationState = "PendingApproval"
	OperationQueued             OperationState = "Queued"
	OperationRunning            OperationState = "Running"
	OperationCancelRequested    OperationState = "CancelRequested"
	OperationSucceeded          OperationState = "Succeeded"
	OperationPartiallySucceeded OperationState = "PartiallySucceeded"
	OperationFailed             OperationState = "Failed"
	OperationCancelled          OperationState = "Cancelled"
	OperationTimedOut           OperationState = "TimedOut"
	OperationInterrupted        OperationState = "Interrupted"
)

type TargetState string

const (
	TargetPending     TargetState = "Pending"
	TargetRunning     TargetState = "Running"
	TargetSucceeded   TargetState = "Succeeded"
	TargetFailed      TargetState = "Failed"
	TargetTimedOut    TargetState = "TimedOut"
	TargetCancelled   TargetState = "Cancelled"
	TargetInterrupted TargetState = "Interrupted"
	// TargetLost is terminal: the command's outcome is unknown (the supervisor
	// vanished, or the host stayed unreachable past the deadline). It is never
	// retried automatically.
	TargetLost TargetState = "Lost"
)

const (
	MaxOperationTargets   = 200
	MaxOperationArgvBytes = 16 << 10
	MaxTargetOutputBytes  = 64 << 10
)

type ActorRef struct {
	UserID     int `json:"userId,omitempty"`
	APITokenID int `json:"apiTokenId,omitempty"`
}

// Bounds of RetrySpec.
const (
	MinRetryAttempts    = 2
	MaxRetryAttempts    = 5
	MaxRetryBackoffSecs = 300
	minRetryBackoffSecs = 1
)

// RetrySpec bounds the attempts on each target of a run.
type RetrySpec struct {
	// MaxAttempts counts every attempt, the first included.
	MaxAttempts int `json:"maxAttempts"`
	// BackoffSeconds is the wait before the second attempt; it doubles for each
	// later one, up to MaxRetryBackoffSecs.
	BackoffSeconds int `json:"backoffSeconds"`
}

// Delay is the wait after the given attempt (1 is the first).
func (r RetrySpec) Delay(attempt int) time.Duration {
	seconds := r.BackoffSeconds
	for i := 1; i < attempt && seconds < MaxRetryBackoffSecs; i++ {
		seconds *= 2
	}
	return time.Duration(min(seconds, MaxRetryBackoffSecs)) * time.Second
}

type OperationTargetSpec struct {
	HostID                ID     `json:"hostId"`
	HostGeneration        uint64 `json:"hostGeneration"`
	DisplayName           string `json:"displayName"`
	AccessProfileID       ID     `json:"accessProfileId,omitempty"`
	AccessProfileRevision uint64 `json:"accessProfileRevision,omitempty"`
}

type OperationSpec struct {
	Targets []OperationTargetSpec `json:"targets"`
	// LeftOut are the hosts the rule selected that this run did not take,
	// because the caller asked for them to be left out.
	LeftOut  []LeftOutHost `json:"leftOut,omitempty"`
	Deadline *time.Time    `json:"deadline,omitempty"`
	// Task is what runs on every target (ADR-081).
	Task TaskSpec `json:"task"`
	// Template is set when a run template built the task (ADR-106 §2).
	Template *RunTemplateRef `json:"template,omitempty"`
	// RetryOf is the finished run this one runs again on hosts that did not
	// succeed there. It records provenance and grants nothing.
	RetryOf ID `json:"retryOf,omitempty"`
	// Reason says why, for whoever approves or reads the run later. It is set
	// at submission and never changes. People write secrets into such fields,
	// so it is shown only to who may see the arguments.
	Reason string `json:"reason,omitempty"`
	// ApprovalReasons say why the run waited for a second person: the rules, or
	// whoever started it asked by choice. Runs from before the field have none.
	ApprovalReasons []ApprovalReason `json:"approvalReasons,omitempty"`
	// Concurrency and Retry say how targets are scheduled; the task table
	// says which tasks take them.
	Concurrency int        `json:"concurrency,omitempty"`
	Retry       *RetrySpec `json:"retry,omitempty"`
}

type TargetResult struct {
	ExitCode   *int       `json:"exitCode,omitempty"`
	Output     string     `json:"output,omitempty"`
	Stdout     string     `json:"stdout,omitempty"`
	Stderr     string     `json:"stderr,omitempty"`
	ErrorClass ErrorClass `json:"errorClass,omitempty"`
	// Explanation says what ErrorClass means. Only an API answer has it.
	Explanation *Explanation `json:"explanation,omitempty"`
	// StdoutBytes and StderrBytes are the streams' full sizes on the host;
	// Truncated means the stored text omits part of them (detached runs keep
	// a head and a tail of each stream).
	StdoutBytes int64 `json:"stdoutBytes,omitempty"`
	StderrBytes int64 `json:"stderrBytes,omitempty"`
	Truncated   bool  `json:"truncated,omitempty"`
}

type OperationTarget struct {
	Spec   OperationTargetSpec `json:"spec"`
	State  TargetState         `json:"state"`
	Result *TargetResult       `json:"result,omitempty"`
	// Launch and Live are set for detached runs: how to reach the command,
	// and its captured output (kept after it ends, so output can be read by
	// byte offset). Live is stored encrypted on its own and never serialized
	// with the target; the output endpoint serves it to callers allowed to
	// see output.
	Launch *LaunchHandle `json:"launch,omitempty"`
	Live   *LiveOutput   `json:"-"`
	// Progress summarizes Live for API readers: sizes and timing, no output.
	Progress *TargetProgressSummary `json:"progress,omitempty"`
	// OutputExpired says the output was cleared by retention (ADR-066); the
	// state, exit code and error class are kept.
	OutputExpired bool `json:"outputExpired,omitempty"`
	// Attempts counts the attempts started on a run marked with retry; zero for
	// other runs. The result is the last attempt's.
	Attempts int `json:"attempts,omitempty"`
}

// WithoutOutput returns a copy of the Operation without the captured output of
// its targets. Sizes, exit codes and error classes stay.
func (o *Operation) WithoutOutput() *Operation {
	out := *o
	out.Status.Targets = append([]OperationTarget(nil), o.Status.Targets...)
	for i := range out.Status.Targets {
		target := &out.Status.Targets[i]
		if target.Result != nil {
			result := *target.Result
			result.Output, result.Stdout, result.Stderr = "", "", ""
			target.Result = &result
		}
		target.Live = nil
	}
	return &out
}

// Approval decisions.
const (
	ApprovalApproved = "approved"
	// ApprovalConfirmed is the only owner releasing a change with a fresh code,
	// because nobody else could approve it (ADR-123 §6).
	ApprovalConfirmed = "confirmed"
	ApprovalRejected  = "rejected"
	ApprovalExpired   = "expired"
)

// OperationApproval is the approval record of a run that needed one.
type OperationApproval struct {
	// ExpiresAt is when a pending run is cancelled if nobody decided.
	ExpiresAt time.Time `json:"expiresAt"`
	// Decision is empty while pending, then approved, confirmed (by the only
	// owner, with a fresh code), rejected or expired.
	Decision        string     `json:"decision,omitempty"`
	DecidedByUserID int        `json:"decidedByUserId,omitempty"`
	DecidedAt       *time.Time `json:"decidedAt,omitempty"`
	// Note says of a confirmed change why the only owner could confirm it.
	Note string `json:"note,omitempty"`
}

type OperationStatus struct {
	State OperationState `json:"state"`
	// Approval is set for runs that needed approval (ADR-066).
	Approval    *OperationApproval `json:"approval,omitempty"`
	CancelAsked bool               `json:"cancelAsked,omitempty"`
	Conditions  []Condition        `json:"conditions,omitempty"`
	Targets     []OperationTarget  `json:"targets"`
}

type Operation struct {
	ID          ID                 `json:"id"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	CreatedBy   ActorRef           `json:"createdBy"`
	Revision    uint64             `json:"revision"`
	CreatedAt   time.Time          `json:"createdAt"`
	StartedAt   *time.Time         `json:"startedAt,omitempty"`
	FinishedAt  *time.Time         `json:"finishedAt,omitempty"`
	Spec        OperationSpec      `json:"spec"`
	Status      OperationStatus    `json:"status"`
	// IdempotencyKey is the submitter's Idempotency-Key (ADR-072), empty
	// when none was sent.
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	// RequestFingerprint is the canonical submit request the key stands for.
	// It is written with the Operation, stored sealed and never serialized.
	RequestFingerprint []byte `json:"-"`
	// ScheduleID and ScheduledFor are set on an Operation a schedule created
	// (ADR-073 §7): there is one Operation per scheduled time.
	ScheduleID   ID         `json:"scheduleId,omitempty"`
	ScheduledFor *time.Time `json:"scheduledFor,omitempty"`
	// OwnerKind and OwnerID name the resource whose controller is woken when
	// the Operation finishes (ADR-074 §3). Both empty or both set; they are
	// fixed at creation and internal to the control plane.
	OwnerKind string `json:"-"`
	OwnerID   ID     `json:"-"`
}

// NewOperation creates a queued Operation of spec.Task on spec.Targets.
func NewOperation(workspaceID domain.WorkspaceID, actor ActorRef, spec OperationSpec, now time.Time) (*Operation, error) {
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	if spec.Task, err = spec.Task.Normalized(); err != nil {
		return nil, err
	}
	if spec.Retry != nil {
		retry := *spec.Retry
		spec.Retry = &retry
	}
	spec.Targets = append([]OperationTargetSpec(nil), spec.Targets...)
	if spec.Reason, err = normalizeReason(spec.Reason); err != nil {
		return nil, err
	}
	op := &Operation{ID: id, WorkspaceID: workspaceID, CreatedBy: actor,
		Revision: 1, CreatedAt: now.UTC(), Spec: spec, Status: OperationStatus{State: OperationQueued}}
	for _, target := range spec.Targets {
		op.Status.Targets = append(op.Status.Targets, OperationTarget{Spec: target, State: TargetPending})
	}
	if err := op.Validate(); err != nil {
		return nil, err
	}
	return op, nil
}

//nolint:gocognit // predates the limit; split when next reworked
func (o *Operation) Validate() error {
	if o == nil || o.ID.Validate() != nil || o.WorkspaceID <= 0 || o.Revision == 0 {
		return fmt.Errorf("%w: operation identity, workspace, and revision are required", ErrInvalidResource)
	}
	if (o.OwnerKind == "") != (o.OwnerID == "") || len(o.OwnerKind) > 64 || len(o.OwnerID) > 64 {
		return fmt.Errorf("%w: an Operation owner needs a bounded kind and ID", ErrInvalidResource)
	}
	if len(o.Spec.Targets) == 0 || len(o.Spec.Targets) > MaxOperationTargets {
		return fmt.Errorf("%w: Operations require a bounded target set", ErrInvalidResource)
	}
	if err := o.Spec.Task.validate(o.Spec.Concurrency, o.Spec.Retry); err != nil {
		return err
	}
	seen := make(map[ID]struct{}, len(o.Spec.Targets))
	for _, target := range o.Spec.Targets {
		if err := target.HostID.Validate(); err != nil || target.HostGeneration == 0 || strings.TrimSpace(target.DisplayName) == "" {
			return fmt.Errorf("%w: operation target identity, generation, and display name are required", ErrInvalidResource)
		}
		if target.AccessProfileID != "" {
			if err := target.AccessProfileID.Validate(); err != nil {
				return fmt.Errorf("%w: operation target access profile ID is invalid", ErrInvalidResource)
			}
		}
		if _, exists := seen[target.HostID]; exists {
			return fmt.Errorf("%w: duplicate operation target %s", ErrInvalidResource, target.HostID)
		}
		seen[target.HostID] = struct{}{}
	}
	if !validOperationState(o.Status.State) || len(o.Status.Targets) != len(o.Spec.Targets) {
		return fmt.Errorf("%w: invalid operation status or target count", ErrInvalidResource)
	}
	if err := ValidateConditions(o.Status.Conditions, o.Revision); err != nil {
		return err
	}
	if o.Status.State == OperationPendingApproval && o.Status.Approval == nil {
		return fmt.Errorf("%w: a run waiting for approval needs its approval record", ErrInvalidResource)
	}
	if (o.Status.State == OperationQueued || o.Status.State == OperationPendingApproval) && (o.StartedAt != nil || o.FinishedAt != nil) {
		return fmt.Errorf("%w: queued Operation cannot have start or finish timestamps", ErrInvalidResource)
	}
	if (o.Status.State == OperationRunning || o.Status.State == OperationCancelRequested) && (o.StartedAt == nil || o.FinishedAt != nil) {
		return fmt.Errorf("%w: active Operation requires a start time and no finish time", ErrInvalidResource)
	}
	if validFinalOperationState(o.Status.State) && o.FinishedAt == nil {
		return fmt.Errorf("%w: terminal Operation requires a finish time", ErrInvalidResource)
	}
	for index, target := range o.Status.Targets {
		if target.Spec != o.Spec.Targets[index] || !validTargetState(target.State) {
			return fmt.Errorf("%w: operation target status does not match immutable target spec", ErrInvalidResource)
		}
		if validFinalOperationState(o.Status.State) && !isFinalTargetState(target.State) {
			return fmt.Errorf("%w: terminal Operation must have terminal targets", ErrInvalidResource)
		}
		if (o.Status.State == OperationQueued || o.Status.State == OperationPendingApproval) && target.State != TargetPending {
			return fmt.Errorf("%w: queued Operation targets must be pending", ErrInvalidResource)
		}
		if (target.State == TargetRunning) && o.Status.State != OperationRunning && o.Status.State != OperationCancelRequested {
			return fmt.Errorf("%w: running target requires an active Operation", ErrInvalidResource)
		}
		if target.Live != nil && (target.Launch == nil || target.State == TargetPending) {
			return fmt.Errorf("%w: only a launched detached target has captured output", ErrInvalidResource)
		}
		if target.Launch != nil && target.State == TargetPending {
			return fmt.Errorf("%w: a pending target has no launch", ErrInvalidResource)
		}
		if target.Result != nil {
			if target.State == TargetPending || target.State == TargetRunning {
				return fmt.Errorf("%w: unfinished target cannot have a result", ErrInvalidResource)
			}
			if len(target.Result.Output)+len(target.Result.Stdout)+len(target.Result.Stderr) > MaxTargetOutputBytes || len(target.Result.ErrorClass) > 128 {
				return fmt.Errorf("%w: operation target result exceeds bounds", ErrInvalidResource)
			}
		}
	}
	return nil
}

// RequireApproval holds a new Operation until an owner other than its
// initiator approves it before expires (ADR-066).
func (o *Operation) RequireApproval(expires time.Time) error {
	if o == nil || o.Status.State != OperationQueued || o.Status.Approval != nil || expires.IsZero() {
		return ErrInvalidTransition
	}
	o.Status.State = OperationPendingApproval
	o.Status.Approval = &OperationApproval{ExpiresAt: expires.UTC()}
	return o.Validate()
}

// ApprovedBySecondPerson says someone other than the initiator approved the run.
// A confirmation by the only owner is no such approval, whoever asked.
func (o *Operation) ApprovedBySecondPerson() bool {
	approval := o.Status.Approval
	return approval != nil && approval.Decision == ApprovalApproved && approval.DecidedByUserID > 0 &&
		approval.DecidedByUserID != o.CreatedBy.UserID
}

// Reject cancels a pending run; nothing has run.
func (o *Operation) Reject(by int, now time.Time) error {
	if err := o.decide(by, now, ApprovalRejected); err != nil {
		return err
	}
	o.cancelUnstarted(now)
	return nil
}

// ExpireApproval cancels a pending run whose window closed.
func (o *Operation) ExpireApproval(now time.Time) error {
	if err := o.decide(0, now, ApprovalExpired); err != nil {
		return err
	}
	o.cancelUnstarted(now)
	return nil
}

func (o *Operation) decide(by int, now time.Time, decision string) error {
	if o == nil || o.Status.State != OperationPendingApproval || o.Status.Approval == nil {
		return ErrNotPendingApproval
	}
	decided := now.UTC()
	o.Status.Approval.Decision, o.Status.Approval.DecidedByUserID, o.Status.Approval.DecidedAt = decision, by, &decided
	return nil
}

func (o *Operation) cancelUnstarted(now time.Time) {
	o.Status.State = OperationCancelled
	finished := now.UTC()
	o.FinishedAt = &finished
	for i := range o.Status.Targets {
		if o.Status.Targets[i].State == TargetPending {
			o.Status.Targets[i].State = TargetCancelled
		}
	}
	o.Revision++
}

func (o *Operation) Start(now time.Time) error {
	if o == nil || o.Status.State != OperationQueued {
		return ErrInvalidTransition
	}
	started := now.UTC()
	o.StartedAt = &started
	o.Status.State = OperationRunning
	o.Revision++
	return nil
}

func (o *Operation) RequestCancel(now time.Time) error {
	if o == nil {
		return ErrInvalidResource
	}
	if o.IsTerminal() {
		return ErrOperationFinished
	}
	if o.Status.CancelAsked {
		return nil
	}
	o.Status.CancelAsked = true
	if o.Status.State == OperationQueued || o.Status.State == OperationPendingApproval {
		o.Status.State = OperationCancelled
		finished := now.UTC()
		o.FinishedAt = &finished
		for i := range o.Status.Targets {
			if o.Status.Targets[i].State == TargetPending {
				o.Status.Targets[i].State = TargetCancelled
			}
		}
	} else {
		o.Status.State = OperationCancelRequested
	}
	o.Revision++
	return nil
}

func (o *Operation) SetTargetState(hostID ID, state TargetState, result *TargetResult) error {
	if o == nil || o.IsTerminal() || (o.Status.State != OperationRunning && o.Status.State != OperationCancelRequested) {
		return ErrInvalidTransition
	}
	if !validTargetState(state) {
		return ErrInvalidTransition
	}
	for i := range o.Status.Targets {
		target := &o.Status.Targets[i]
		if target.Spec.HostID != hostID {
			continue
		}
		if target.State != TargetPending && target.State != TargetRunning {
			return ErrOperationFinished
		}
		if result != nil {
			target.Result = NormalizeTargetResult(result)
		}
		target.State = state
		o.Revision++
		return o.Validate()
	}
	return ErrOperationNotFound
}

func (o *Operation) Finish(state OperationState, now time.Time) error {
	if o == nil || !validFinalOperationState(state) {
		return fmt.Errorf("%w: final operation state is required", ErrInvalidResource)
	}
	if o.IsTerminal() {
		return ErrOperationFinished
	}
	if state == OperationSucceeded || state == OperationPartiallySucceeded || state == OperationFailed {
		for _, target := range o.Status.Targets {
			if !isFinalTargetState(target.State) {
				return fmt.Errorf("%w: all targets must be terminal before operation completion", ErrInvalidTransition)
			}
		}
	}
	if state == OperationCancelled || state == OperationTimedOut || state == OperationInterrupted {
		targetState := TargetCancelled
		if state == OperationTimedOut {
			targetState = TargetTimedOut
		}
		if state == OperationInterrupted {
			targetState = TargetInterrupted
		}
		for i := range o.Status.Targets {
			if !isFinalTargetState(o.Status.Targets[i].State) {
				o.Status.Targets[i].State = targetState
			}
		}
	}
	o.Status.State = state
	finished := now.UTC()
	o.FinishedAt = &finished
	o.Revision++
	return o.Validate()
}

func (o *Operation) IsTerminal() bool { return o == nil || validFinalOperationState(o.Status.State) }

func validOperationState(state OperationState) bool {
	switch state {
	case OperationPendingApproval, OperationQueued, OperationRunning, OperationCancelRequested, OperationSucceeded,
		OperationPartiallySucceeded, OperationFailed, OperationCancelled, OperationTimedOut, OperationInterrupted:
		return true
	default:
		return false
	}
}

func validFinalOperationState(state OperationState) bool {
	switch state {
	case OperationSucceeded, OperationPartiallySucceeded, OperationFailed, OperationCancelled, OperationTimedOut, OperationInterrupted:
		return true
	default:
		return false
	}
}

func validTargetState(state TargetState) bool {
	switch state {
	case TargetPending, TargetRunning, TargetSucceeded, TargetFailed, TargetTimedOut, TargetCancelled, TargetInterrupted, TargetLost:
		return true
	default:
		return false
	}
}

func isFinalTargetState(state TargetState) bool {
	return state != TargetPending && state != TargetRunning
}

// NormalizeTargetResult returns a sanitized copy of result bounded to
// MaxTargetOutputBytes, exactly as SetTargetState stores it. Repositories that
// write a single target use it so per-target writes keep the same invariants.
func NormalizeTargetResult(result *TargetResult) *TargetResult {
	if result == nil {
		return nil
	}
	copyResult := *result
	copyResult.Output = sanitizeOutput(copyResult.Output, MaxTargetOutputBytes)
	remaining := MaxTargetOutputBytes - len(copyResult.Output)
	copyResult.Stdout = sanitizeOutput(copyResult.Stdout, remaining)
	remaining -= len(copyResult.Stdout)
	if remaining < 0 {
		remaining = 0
	}
	copyResult.Stderr = sanitizeOutput(copyResult.Stderr, remaining)
	copyResult.ErrorClass = ErrorClass(sanitizeMessage(string(copyResult.ErrorClass), 128))
	return &copyResult
}

// TargetProgress orders target states: pending < running < terminal. Target
// state only ever moves forward, which lets repositories reject writes based
// on a stale view instead of silently moving a target backwards.
func TargetProgress(state TargetState) int {
	switch state {
	case TargetPending:
		return 0
	case TargetRunning:
		return 1
	default:
		return 2
	}
}

// ValidTargetState reports whether state is a known target state.
func ValidTargetState(state TargetState) bool { return validTargetState(state) }

// sanitizeOutput bounds command output and removes control characters except
// newline and tab, so output keeps its lines but cannot carry terminal escape
// sequences. Invalid UTF-8 is replaced.
func sanitizeOutput(value string, limit int) string {
	value = strings.ToValidUTF8(value, "\uFFFD")
	value = strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return ' '
		}
		return r
	}, value)
	if len(value) > limit {
		value = value[:limit]
		for len(value) > 0 && !utf8.ValidString(value) {
			value = value[:len(value)-1] // do not split a rune
		}
	}
	return strings.TrimRight(value, " ")
}

// MaxRunReason is how long the reason of a run may be, in characters.
const MaxRunReason = 200

// normalizeReason trims a reason and keeps it to one bounded line. Text that
// only looks harmful, such as markup or right-to-left marks, is the reader's
// to show safely.
func normalizeReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case !utf8.ValidString(reason):
		return "", fmt.Errorf("%w: a reason must be UTF-8 text", ErrInvalidResource)
	case utf8.RuneCountInString(reason) > MaxRunReason:
		return "", fmt.Errorf("%w: a reason is at most %d characters", ErrInvalidResource, MaxRunReason)
	case strings.ContainsFunc(reason, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }):
		return "", fmt.Errorf("%w: a reason is one line without control characters", ErrInvalidResource)
	}
	return reason, nil
}
