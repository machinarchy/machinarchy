package service

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func (s *OperationService) GetOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Operation, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	execute, err := s.mayShowOutput(ctx, principal, op)
	if err != nil {
		return nil, err
	}
	if !execute {
		return redactOperation(op), nil
	}
	return withoutPlanKey(op), nil
}

// redactOperation removes the task input and captured output, which can
// carry secrets, for principals who may only read operations. This matches
// the legacy runs API, which shows output only to callers allowed to execute
// (AUDIT S-04). State, timing, exit codes and error classes stay visible.
func redactOperation(op *resource.Operation) *resource.Operation {
	redacted := *op
	redacted.Spec.Task = op.Spec.Task.Redacted()
	redacted.Spec.Reason = ""
	redacted.Status.Targets = make([]resource.OperationTarget, len(op.Status.Targets))
	for i, target := range op.Status.Targets {
		if target.Result != nil {
			result := *target.Result
			result.Output, result.Stdout, result.Stderr = "", "", ""
			target.Result = &result
		}
		target.Live = nil
		redacted.Status.Targets[i] = target
	}
	return &redacted
}

// ExportOperation returns a finished Operation with its stored output as one
// document (ADR-066). Output can carry secrets, so it needs the permission to
// execute runs, as the output endpoint does; the export is audited before the
// data is returned, and refused when it cannot be recorded.
func (s *OperationService) ExportOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.OperationExport, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if !principal.Role.Allows(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if !op.IsTerminal() {
		return nil, resource.ErrOperationNotFinished
	}
	if err := s.operations.RecordOperationExport(ctx, principal.WorkspaceID, op.ID, len(op.Status.Targets)); err != nil {
		return nil, fmt.Errorf("record Operation export: %w", err)
	}
	return &resource.OperationExport{ExportedAt: time.Now().UTC(), Operation: withoutPlanKey(op)}, nil
}

// TargetOutput returns one output stream of one Operation target: live
// while a detached command runs, final afterwards. Output can carry
// secrets, so only principals allowed to execute runs may read it, as with
// GetOperation's unredacted view (AUDIT S-04).
func (s *OperationService) TargetOutput(ctx context.Context, principal domain.Principal, id, hostID resource.ID, stream resource.OutputStream, from int64) (*resource.TargetOutput, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if !principal.Scoped() && !principal.Role.Allows(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	if (stream != resource.StreamStdout && stream != resource.StreamStderr) || from < 0 {
		return nil, fmt.Errorf("%w: stream must be stdout or stderr", domain.ErrInvalidInput)
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if principal.Scoped() {
		if execute, err := s.mayShowOutput(ctx, principal, op); err != nil {
			return nil, err
		} else if !execute {
			return nil, domain.ErrPermissionDenied
		}
	}
	for _, target := range op.Status.Targets {
		if target.Spec.HostID == hostID {
			output := target.OutputOf(op.ID, stream, from)
			return &output, nil
		}
	}
	return nil, resource.ErrOperationNotFound
}
