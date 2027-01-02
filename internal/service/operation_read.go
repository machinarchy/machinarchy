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
	shown, _, err := s.shownOperation(ctx, principal, op)
	return shown, err
}

// shownOperation is what the principal may see of op, and whether that
// includes its output.
func (s *OperationService) shownOperation(ctx context.Context, principal domain.Principal, op *resource.Operation) (*resource.Operation, bool, error) {
	execute, err := s.mayShowOutput(ctx, principal, op)
	if err != nil {
		return nil, false, err
	}
	if op, err = s.withVisibleLeftOut(ctx, principal, op); err != nil {
		return nil, false, err
	}
	if !execute && ownRequest(principal, op) {
		return requestAsAuthor(op), false, nil
	}
	if !execute {
		return redactOperation(op), false, nil
	}
	if op, err = s.actors.withRoleReason(ctx, principal, op, s.builder.rules.now()); err != nil {
		return nil, false, err
	}
	return withoutPlanKey(op), true, nil
}

// redactOperation removes the task input and captured output, which can
// carry secrets, for principals who may only read operations. This matches
// the legacy runs API, which shows output only to callers allowed to execute
// (AUDIT S-04). State, timing, exit codes and error classes stay visible.
func redactOperation(op *resource.Operation) *resource.Operation {
	redacted := op.WithoutOutput()
	redacted.Spec.Task = op.Spec.Task.Redacted()
	redacted.Spec.Reason = ""
	// The rules name programs; that a person asked says nothing about them.
	redacted.Spec.ApprovalReasons = nil
	if resource.AskedByChoice(op.Spec.ApprovalReasons) {
		redacted.Spec.ApprovalReasons = []resource.ApprovalReason{{Code: resource.ApprovalAsked}}
	}
	return redacted
}

// ExportOperation returns a finished Operation with its stored output as one
// document (ADR-066). Output can carry secrets, so it needs the permission to
// execute runs, as the output endpoint does; the export is audited before the
// data is returned, and refused when it cannot be recorded.
func (s *OperationService) ExportOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.OperationExport, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	// Before anything is read: whoever runs nothing learns nothing.
	if !worksSomewhere(principal, domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	// A token limited to environments does not reach this route.
	if !principal.Scoped() {
		if err := s.requireOutput(ctx, principal, op); err != nil {
			return nil, err
		}
	} else if !principal.Role.Allows(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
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
	if !principal.Scoped() && !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	if (stream != resource.StreamStdout && stream != resource.StreamStderr) || from < 0 {
		return nil, fmt.Errorf("%w: stream must be stdout or stderr", domain.ErrInvalidInput)
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if err := s.requireOutput(ctx, principal, op); err != nil {
		return nil, err
	}
	for _, target := range op.Status.Targets {
		if target.Spec.HostID == hostID {
			output := target.OutputOf(op.ID, stream, from)
			return &output, nil
		}
	}
	return nil, resource.ErrOperationNotFound
}
