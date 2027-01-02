package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// linkRetry records on operation that it retries the run id, after checking
// that it does: the old run is in the same workspace, visible to the principal
// with its arguments, and finished, every host was one of its targets and did not succeed there,
// and the work is the same.
// It grants nothing; the submission has already passed the checks of any run.
func (s *OperationService) linkRetry(ctx context.Context, principal domain.Principal, operation *resource.Operation, id resource.ID) error {
	if id == "" {
		return nil
	}
	// A run of another workspace, or one a scoped token cannot see (ADR-111 §5),
	// is not found, like one that does not exist.
	old, err := s.operations.GetOperation(ctx, operation.WorkspaceID, id)
	var shown bool
	if err == nil {
		shown, err = s.mayShowOutput(ctx, principal, old)
		shown = shown || ownRequest(principal, old)
	}
	if errors.Is(err, resource.ErrOperationNotFound) {
		return fmt.Errorf("%w: retryOf: there is no such run", domain.ErrInvalidInput)
	}
	if err != nil {
		return err
	}
	// Before anything is compared: accepting the link, or another refusal, would
	// confirm a guess of the arguments.
	if !shown {
		return fmt.Errorf("%w: retryOf: you may not see what that run did, so it cannot be recorded as retried", domain.ErrInvalidInput)
	}
	if !old.IsTerminal() {
		return fmt.Errorf("%w: retryOf: that run has not finished", domain.ErrInvalidInput)
	}
	if !sameWork(old.Spec.Task, operation.Spec.Task) {
		return fmt.Errorf("%w: retryOf: that run did something else", domain.ErrInvalidInput)
	}
	for _, target := range operation.Spec.Targets {
		if !slices.ContainsFunc(old.Status.Targets, func(before resource.OperationTarget) bool {
			return before.Spec.HostID == target.HostID && before.State != resource.TargetSucceeded
		}) {
			return fmt.Errorf("%w: retryOf: host %s did not fail in that run", domain.ErrInvalidInput, target.DisplayName)
		}
	}
	operation.Spec.RetryOf = old.ID
	return nil
}

// sameWork compares what two tasks do, not how they are run: a retry may
// change the timeout and whether the session stays open.
func sameWork(a, b resource.TaskSpec) bool {
	if a.Name != b.Name {
		return false
	}
	if a.IsCommand() {
		return slices.Equal(a.Argv(), b.Argv())
	}
	if a.EmptyInput() || b.EmptyInput() {
		return a.EmptyInput() == b.EmptyInput()
	}
	var left, right any
	return json.Unmarshal(a.Input, &left) == nil && json.Unmarshal(b.Input, &right) == nil && reflect.DeepEqual(left, right)
}
