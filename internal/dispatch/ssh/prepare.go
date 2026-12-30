package ssh

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// preparer is the part of the executor that changes a Host's root executor
// service (ADR-075 §4.4).
type preparer interface {
	Prepare(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
		request resource.PrepareRequest) (resource.PrepareResult, error)
}

// looker is the part of the executor that reads a Host's allow list.
type looker interface {
	Look(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (resource.ExecutorLook, error)
}

var errAuditUnavailable = errors.New("the change cannot be audited")

// PrepareExecutor runs one approved executor.prepare target. revision is the
// profile with sudo that the Operation names. It is sent once, never retried.
func (a *Adapter) PrepareExecutor(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision) {
	a.inFactsSlot(ctx, key, d, host, revision, a.prepareTarget)
}

// LookAtExecutor runs one executor.look target with the Host's own login. It
// only reads (ADR-133 §2).
func (a *Adapter) LookAtExecutor(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision) {
	a.inFactsSlot(ctx, key, d, host, revision, a.lookTarget)
}

// inFactsSlot runs one target in one of the slots that bound such sessions, and
// reports how it ended.
func (a *Adapter) inFactsSlot(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision,
	run func(context.Context, resource.OperationKey, resource.Dispatch, *resource.Host, *resource.AccessProfileRevision) (resource.TargetState, *resource.TargetResult)) {
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go a.sink.WatchCancellation(callCtx, key, cancel)
	persist := context.WithoutCancel(ctx)
	report := func(state resource.TargetState, result *resource.TargetResult) {
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, state, result)
	}
	select {
	case a.factsSlots <- struct{}{}:
		defer func() { <-a.factsSlots }()
	case <-callCtx.Done():
		if a.sink.Base().Err() != nil {
			report(resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped})
		} else if current, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
			report(resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled})
		}
		return
	}
	state, result := run(callCtx, key, d, host, revision)
	report(state, result)
}

func (a *Adapter) lookTarget(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision) (resource.TargetState, *resource.TargetResult) {
	op := d.Operation
	failed := func(class resource.ErrorClass) (resource.TargetState, *resource.TargetResult) {
		return resource.TargetFailed, &resource.TargetResult{ErrorClass: class}
	}
	service, ok := a.deps.Executor.(looker)
	switch {
	case !ok:
		return failed(resource.ErrorClassExecutorUnavailable)
	case !op.Spec.Task.EmptyInput():
		return failed(resource.ErrorClassInvalidInput)
	}
	var look resource.ExecutorLook
	timedOut := false
	err := a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, func() (err error) {
		callCtx, cancel := context.WithTimeout(ctx, time.Duration(op.Spec.Task.TimeoutSeconds)*time.Second)
		defer cancel()
		look, err = service.Look(callCtx, host, revision, string(op.ID))
		timedOut = errors.Is(callCtx.Err(), context.DeadlineExceeded)
		return err
	})
	if state, result, ended := a.prepareStopped(ctx, err); ended {
		return state, result
	}
	switch {
	case prepareErrorClass(err) != "":
		return failed(prepareErrorClass(err))
	case err != nil && executorErrorClass(err) != "":
		return failed(executorErrorClass(err))
	case err != nil && timedOut:
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassTimeout}
	case err != nil:
		return failed(connectionErrorClass(err))
	}
	output, err := json.Marshal(look)
	if err != nil || len(output) > resource.MaxTargetOutputBytes {
		return failed(resource.ErrorClassAllowListUnreadable)
	}
	a.sink.RecordAllowList(context.WithoutCancel(ctx), key.WorkspaceID, d.Target, look.Service, look.List)
	return resource.TargetSucceeded, &resource.TargetResult{Output: string(output)}
}

// prepareErrorClass names what the Host itself answered. It is empty for no error
// and for one of the connection or the executor's build.
func prepareErrorClass(err error) resource.ErrorClass {
	for _, known := range []struct {
		err   error
		class resource.ErrorClass
	}{
		{resource.ErrSudoUnavailable, resource.ErrorClassSudoUnavailable},
		{resource.ErrNoSystemd, resource.ErrorClassSystemdUnavailable},
		{domain.ErrInvalidInput, resource.ErrorClassLoginUserUnsupported}, // refused before anything was sent
		{resource.ErrLoginUnknown, resource.ErrorClassLoginUserUnknown},
		{resource.ErrAgentInstalled, resource.ErrorClassAgentInstalled},
		{resource.ErrAllowListChanged, resource.ErrorClassAllowListChanged},
		{resource.ErrAllowListChangedLate, resource.ErrorClassAllowListChangedLate},
		{resource.ErrAllowListUnreadable, resource.ErrorClassAllowListUnreadable},
		{resource.ErrPrepareFailed, resource.ErrorClassPrepareFailed},
	} {
		if errors.Is(err, known.err) {
			return known.class
		}
	}
	return ""
}

func (a *Adapter) prepareTarget(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision) (resource.TargetState, *resource.TargetResult) {
	op := d.Operation
	failed := func(class resource.ErrorClass) (resource.TargetState, *resource.TargetResult) {
		return resource.TargetFailed, &resource.TargetResult{ErrorClass: class}
	}
	// Whatever created the Operation, nothing runs as root without approval.
	if !op.MayPrepareHosts() {
		return failed(resource.ErrorClassApprovalMissing)
	}
	input, err := op.Spec.Task.PrepareInput()
	change, list, _, ok := input.ForHost(host.Metadata.ID)
	if err != nil || !ok || input.Profile != revision.ProfileID || !input.Access.Is(revision) || host.Spec.AccessProfileID == revision.ProfileID {
		return failed(resource.ErrorClassInvalidInput)
	}
	if change.AfterSum == resource.NoAllowFile {
		list = ""
	}
	// Optional: only the real installer can set up sudo; Executor is just what
	// running tasks needs.
	service, ok := a.deps.Executor.(preparer)
	if !ok {
		return failed(resource.ErrorClassExecutorUnavailable)
	}
	var ownRevision *resource.AccessProfileRevision
	err = a.sink.ReadUntilAnswered(ctx, ctx, key, op.Spec.Deadline, func(ctx context.Context) error {
		own, err := a.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, host.Spec.AccessProfileID)
		if err != nil {
			return err
		}
		ownRevision, err = a.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, own.ID, own.CurrentRevision)
		return err
	})
	if state, result, ended := a.prepareStopped(ctx, err); ended {
		return state, result
	}
	if err != nil || ownRevision.Spec.Connector != resource.ConnectorSSH {
		return failed(resource.ErrorClassAccessProfileUnavailable)
	}
	login := ownRevision.Spec.Username
	// Another login, or other credentials for it, were never approved.
	if (change.Login != resource.PrepareLogin{User: login, Profile: ownRevision.ProfileID, Revision: ownRevision.Revision}) {
		return failed(resource.ErrorClassLoginUserChanged)
	}
	// The sudo login reaches the Host's address and pinned keys.
	elevated := *host
	elevated.Spec.AccessProfileID = revision.ProfileID
	details := prepareAuditDetails(op, input, change, login)
	audited := false
	request := resource.PrepareRequest{
		LoginUser: login, BeforeSum: change.BeforeSum, List: list, AfterSum: change.AfterSum, Remove: input.Remove,
		Before: func(about resource.PrepareResult) error {
			details["executor_version"], details["key_fingerprint"] = about.Version, about.KeyFingerprint
			err := a.sink.Operations.AuditExecutorPrepare(context.WithoutCancel(ctx), key.WorkspaceID, host.Metadata.ID, details)
			audited = err == nil
			if err != nil {
				return errors.Join(errAuditUnavailable, err)
			}
			return nil
		}}
	var written resource.PrepareResult
	var unknown error
	timedOut := false
	err = a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, func() (err error) {
		callCtx, cancel := context.WithTimeout(ctx, time.Duration(op.Spec.Task.TimeoutSeconds)*time.Second)
		defer cancel()
		written, err = service.Prepare(callCtx, &elevated, revision, string(op.ID), request)
		timedOut = errors.Is(callCtx.Err(), context.DeadlineExceeded)
		if errors.Is(err, resource.ErrPrepareUnknown) {
			unknown = err // past its first look at the Host: never repeated
			return nil
		}
		return err
	})
	err = errors.Join(err, unknown)
	if err != nil {
		a.sink.Logger.Warn("preparing the root executor failed", "operation_id", key.ID, "host_id", host.Metadata.ID, "error", err)
	}
	if audited {
		a.auditPrepared(ctx, key, host.Metadata.ID, err)
	}
	stopState, stopResult, stopped := a.prepareStopped(ctx, err)
	switch {
	case errors.Is(err, resource.ErrPrepareUnknown):
		return resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassOutcomeUnknown}
	case errors.Is(err, errAuditUnavailable):
		return failed(resource.ErrorClassAuditFailed)
	case prepareErrorClass(err) != "":
		return failed(prepareErrorClass(err))
	case stopped:
		return stopState, stopResult
	case err != nil && timedOut:
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassTimeout}
	case err != nil && executorErrorClass(err) != "":
		return failed(executorErrorClass(err))
	case err != nil:
		return failed(connectionErrorClass(err))
	}
	output, err := json.Marshal(struct {
		ExecutorVersion string `json:"executorVersion"`
		KeyFingerprint  string `json:"keyFingerprint"`
		LoginUser       string `json:"loginUser"`
		AllowSHA256     string `json:"allowSha256"`
		Added           int    `json:"added"`
		Dropped         int    `json:"dropped"`
		Removed         bool   `json:"removed"`
		// OtherLogins still may use the root service: whoever wants only
		// LoginUser there takes them out of the group machinarchy-exec.
		OtherLogins []string `json:"otherLogins,omitempty"`
	}{written.Version, written.KeyFingerprint, login, change.AfterSum, len(change.Add), len(change.Drop), input.Remove, written.OtherLogins})
	if err != nil {
		return failed(resource.ErrorClassPrepareFailed)
	}
	code, version := "", written.Version
	if input.Remove {
		code, version = agentv1.CodePrivilegedExecutorMissing, ""
	}
	a.recordRootExecutor(ctx, key, d.Target, code, version)
	a.sink.RecordAllowList(context.WithoutCancel(ctx), key.WorkspaceID, d.Target, !input.Remove, list)
	return resource.TargetSucceeded, &resource.TargetResult{Output: string(output)}
}

// prepareAuditDetails says what is about to change on one Host, and who agreed.
func prepareAuditDetails(op *resource.Operation, input resource.PrepareInput, change resource.PrepareList, login string) map[string]string {
	added := make([]string, len(change.Add))
	for i, line := range change.Add {
		added[i] = line.Line
	}
	details := map[string]string{
		"operation_id": string(op.ID), "login_user": login, "remove": strconv.FormatBool(input.Remove),
		"list_before": change.BeforeSum, "list_after": change.AfterSum,
		"requested_by": strconv.Itoa(op.CreatedBy.UserID),
	}
	// A confirmation by the only owner is never called an approval.
	details["decision"] = op.Status.Approval.Decision
	details[op.Status.Approval.Decision+"_by"] = strconv.Itoa(op.Status.Approval.DecidedByUserID)
	names := make([]string, len(input.Assignments))
	for i, assignment := range input.Assignments {
		names[i] = fmt.Sprintf("%s@%d", assignment.Name, assignment.Revision)
	}
	details["added_lines"], details["dropped_lines"] = strconv.Itoa(len(added)), strconv.Itoa(len(change.Drop))
	for name, text := range map[string]string{"added": strings.Join(added, "\n"), "dropped": strings.Join(change.Drop, "\n"),
		"assignments": strings.Join(names, ",")} {
		if text == "" {
			continue
		}
		// An event cuts a long text and the Operation is deleted some day, so the
		// SHA-256 always says which text it was.
		details[name+"_sha256"] = fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
		if utf8.RuneCountInString(text) <= domain.MaxAuditDetailValue {
			details[name] = text
		}
	}
	return details
}

// auditPrepared records how a change that was announced ended. The Host is as it
// is by now, so a failure to record it is only logged.
func (a *Adapter) auditPrepared(ctx context.Context, key resource.OperationKey, hostID resource.ID, err error) {
	outcome := "done"
	switch {
	case errors.Is(err, resource.ErrPrepareUnknown):
		outcome = string(resource.ErrorClassOutcomeUnknown)
	case err != nil:
		outcome = string(prepareErrorClass(err) + executorErrorClass(err))
		if outcome == "" {
			outcome = "failed"
		}
	}
	if err := a.sink.Operations.AuditExecutorPrepared(context.WithoutCancel(ctx), key.WorkspaceID, hostID,
		map[string]string{"operation_id": string(key.ID), "outcome": outcome}); err != nil {
		a.sink.Logger.Warn("record how preparing the root executor ended", "operation_id", key.ID, "host_id", hostID, "error", err)
	}
}

// prepareStopped is the outcome of a target that a cancel, the Operation's
// deadline or a stop of the worker ended with err before it changed the Host.
func (a *Adapter) prepareStopped(ctx context.Context, err error) (resource.TargetState, *resource.TargetResult, bool) {
	if state, result, ended := waitEnded(err); ended {
		return state, result, true
	}
	if err == nil || ctx.Err() == nil {
		return "", nil, false
	}
	if a.sink.Base().Err() != nil {
		return resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped}, true
	}
	return resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled}, true
}
