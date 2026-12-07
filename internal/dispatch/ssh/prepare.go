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
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
)

// preparer is the part of the executor that changes a Host's root executor
// service (ADR-075 §4.4).
type preparer interface {
	Prepare(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
		request executor.PrepareRequest) (executor.PrepareResult, error)
}

var errAuditUnavailable = errors.New("the change cannot be audited")

// PrepareExecutor runs one approved executor.prepare target. revision is the
// profile with sudo that the Operation names. It is sent once, never retried.
func (a *Adapter) PrepareExecutor(key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision) {
	ctx, release := a.sink.Lease(key, d.Target.HostID, func() int { return d.Attempt })
	defer release()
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
			report(resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"})
		}
		return
	}
	state, result := a.prepareTarget(callCtx, key, d, host, revision)
	report(state, result)
}

func (a *Adapter) prepareTarget(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision) (resource.TargetState, *resource.TargetResult) {
	op := d.Operation
	failed := func(class string) (resource.TargetState, *resource.TargetResult) {
		return resource.TargetFailed, &resource.TargetResult{ErrorClass: class}
	}
	// Whatever created the Operation, nothing runs as root without approval.
	if !op.ApprovedBySecondPerson() {
		return failed("approval_missing")
	}
	input, err := op.Spec.Task.PrepareInput()
	if err != nil || input.Profile != revision.ProfileID || host.Spec.AccessProfileID == revision.ProfileID {
		return failed("invalid_input")
	}
	service, ok := a.deps.Executor.(preparer)
	if !ok {
		return failed("executor_unavailable")
	}
	auditor, ok := a.sink.Operations.(resource.ExecutorPrepareAuditor)
	if !ok {
		return failed("audit_failed")
	}
	own, err := a.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, host.Spec.AccessProfileID)
	if err != nil {
		return failed("access_profile_unavailable")
	}
	ownRevision, err := a.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, own.ID, own.CurrentRevision)
	if err != nil || ownRevision.Spec.Connector != resource.ConnectorSSH {
		return failed("access_profile_unavailable")
	}
	login := ownRevision.Spec.Username
	// The sudo login reaches the Host's address and pinned keys.
	elevated := *host
	elevated.Spec.AccessProfileID = revision.ProfileID
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(op.Spec.Task.TimeoutSeconds)*time.Second)
	defer cancel()
	written, err := service.Prepare(callCtx, &elevated, revision, string(op.ID), executor.PrepareRequest{
		LoginUser: login, Allow: input.Allow, Remove: input.Remove,
		Before: func(about executor.PrepareResult) error {
			err := auditor.AuditExecutorPrepare(context.WithoutCancel(ctx), key.WorkspaceID, host.Metadata.ID, map[string]string{
				"operation_id": string(op.ID), "executor_version": about.Version, "key_fingerprint": about.KeyFingerprint,
				"allow": strings.Join(input.Allow, ","), "login_user": login, "remove": strconv.FormatBool(input.Remove),
				"requested_by": strconv.Itoa(op.CreatedBy.UserID), "approved_by": strconv.Itoa(op.Status.Approval.DecidedByUserID)})
			if err != nil {
				return errors.Join(errAuditUnavailable, err)
			}
			return nil
		}})
	if err != nil {
		a.sink.Logger.Warn("preparing the root executor failed", "operation_id", key.ID, "host_id", host.Metadata.ID, "error", err)
	}
	switch {
	case errors.Is(err, executor.ErrPrepareUnknown):
		return resource.TargetInterrupted, &resource.TargetResult{ErrorClass: errorClassOutcomeUnknown}
	case errors.Is(err, errAuditUnavailable):
		return failed("audit_failed")
	case errors.Is(err, executor.ErrSudoUnavailable):
		return failed("sudo_unavailable")
	case errors.Is(err, executor.ErrNoSystemd):
		return failed("systemd_unavailable")
	case errors.Is(err, domain.ErrInvalidInput):
		// Refused before anything was sent: the name cannot go to a root command.
		return failed("login_user_unsupported")
	case errors.Is(err, executor.ErrLoginUnknown):
		return failed("login_user_unknown")
	case errors.Is(err, executor.ErrAgentInstalled):
		return failed("agent_installed")
	case errors.Is(err, executor.ErrPrepareFailed):
		return failed("prepare_failed")
	case err != nil && ctx.Err() != nil:
		if a.sink.Base().Err() != nil {
			return resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped}
		}
		return resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"}
	case err != nil && errors.Is(callCtx.Err(), context.DeadlineExceeded):
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: "timeout"}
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
		return failed("prepare_failed")
	}
	code, version := "", written.Version
	if input.Remove {
		code, version = agentv1.CodePrivilegedExecutorMissing, ""
	}
	a.recordRootExecutor(ctx, key, d.Target, code, version)
	return resource.TargetSucceeded, &resource.TargetResult{Output: string(output)}
}
