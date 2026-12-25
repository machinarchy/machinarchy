package ssh

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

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

var errAuditUnavailable = errors.New("the change cannot be audited")

// PrepareExecutor runs one approved executor.prepare target. revision is the
// profile with sudo that the Operation names. It is sent once, never retried.
func (a *Adapter) PrepareExecutor(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision) {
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
	state, result := a.prepareTarget(callCtx, key, d, host, revision)
	report(state, result)
}

func (a *Adapter) prepareTarget(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision) (resource.TargetState, *resource.TargetResult) {
	op := d.Operation
	failed := func(class resource.ErrorClass) (resource.TargetState, *resource.TargetResult) {
		return resource.TargetFailed, &resource.TargetResult{ErrorClass: class}
	}
	// Whatever created the Operation, nothing runs as root without approval.
	if !op.ApprovedBySecondPerson() {
		return failed(resource.ErrorClassApprovalMissing)
	}
	input, err := op.Spec.Task.PrepareInput()
	if err != nil || input.Profile != revision.ProfileID || host.Spec.AccessProfileID == revision.ProfileID {
		return failed(resource.ErrorClassInvalidInput)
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
	// The sudo login reaches the Host's address and pinned keys.
	elevated := *host
	elevated.Spec.AccessProfileID = revision.ProfileID
	request := resource.PrepareRequest{
		LoginUser: login, Allow: input.Allow, Remove: input.Remove,
		Before: func(about resource.PrepareResult) error {
			err := a.sink.Operations.AuditExecutorPrepare(context.WithoutCancel(ctx), key.WorkspaceID, host.Metadata.ID, map[string]string{
				"operation_id": string(op.ID), "executor_version": about.Version, "key_fingerprint": about.KeyFingerprint,
				"allow": strings.Join(input.Allow, ","), "login_user": login, "remove": strconv.FormatBool(input.Remove),
				"requested_by": strconv.Itoa(op.CreatedBy.UserID), "approved_by": strconv.Itoa(op.Status.Approval.DecidedByUserID)})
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
	stopState, stopResult, stopped := a.prepareStopped(ctx, err)
	switch {
	case errors.Is(err, resource.ErrPrepareUnknown):
		return resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassOutcomeUnknown}
	case errors.Is(err, errAuditUnavailable):
		return failed(resource.ErrorClassAuditFailed)
	case errors.Is(err, resource.ErrSudoUnavailable):
		return failed(resource.ErrorClassSudoUnavailable)
	case errors.Is(err, resource.ErrNoSystemd):
		return failed(resource.ErrorClassSystemdUnavailable)
	case errors.Is(err, domain.ErrInvalidInput):
		// Refused before anything was sent: the name cannot go to a root command.
		return failed(resource.ErrorClassLoginUserUnsupported)
	case errors.Is(err, resource.ErrLoginUnknown):
		return failed(resource.ErrorClassLoginUserUnknown)
	case errors.Is(err, resource.ErrAgentInstalled):
		return failed(resource.ErrorClassAgentInstalled)
	case errors.Is(err, resource.ErrPrepareFailed):
		return failed(resource.ErrorClassPrepareFailed)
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
		ExecutorVersion string   `json:"executorVersion"`
		KeyFingerprint  string   `json:"keyFingerprint"`
		LoginUser       string   `json:"loginUser"`
		Allow           []string `json:"allow"`
		Removed         bool     `json:"removed"`
	}{written.Version, written.KeyFingerprint, login, input.Allow, input.Remove})
	if err != nil {
		return failed(resource.ErrorClassPrepareFailed)
	}
	code, version := "", written.Version
	if input.Remove {
		code, version = agentv1.CodePrivilegedExecutorMissing, ""
	}
	a.recordRootExecutor(ctx, key, d.Target, code, version)
	return resource.TargetSucceeded, &resource.TargetResult{Output: string(output)}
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
