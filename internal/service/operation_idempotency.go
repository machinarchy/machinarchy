package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// TaskRequest is what a submission asks to run, and how.
type TaskRequest struct {
	Task        resource.TaskSpec   `json:"task"`
	Concurrency int                 `json:"concurrency,omitempty"`
	Retry       *resource.RetrySpec `json:"retry,omitempty"`
	// RetryOf names the run this submission retries. A schedule never sets it.
	RetryOf resource.ID `json:"retryOf,omitempty"`
	// Reason says why. A schedule never sets it, and a retry does not copy it.
	Reason string `json:"reason,omitempty"`
	// SkipUnsupported asks to leave out the hosts of a rule that cannot run
	// the program, and to record them on the run. A schedule never sets it.
	SkipUnsupported bool `json:"skipUnsupported,omitempty"`
	// AskApproval holds the run for a second person though no rule asks. A
	// schedule never sets it.
	AskApproval bool `json:"askApproval,omitempty"`
	// mayAsk lets the right to run be missing for a host. Only SubmitOperation
	// sets it, so that nothing else that starts runs can ask.
	mayAsk bool
	// leftOut is what the rule's resolution left out.
	leftOut []resource.LeftOutHost
}

// SubmitRequest is what an idempotency key stands for: the task, how it is
// scheduled and the Hosts as the caller named them. The previewed targets hash
// and environment confirmations are not part of it (ADR-072 §1).
type SubmitRequest struct {
	HostIDs []resource.ID      `json:"hostIds,omitempty"`
	Targets *domain.TargetRule `json:"targets,omitempty"`
	// Template is set in place of a task.
	Template *TemplateRun `json:"template,omitempty"`
	TaskRequest
}

func (r SubmitRequest) fingerprint() ([]byte, error) {
	r.HostIDs = slices.Clone(r.HostIDs)
	slices.Sort(r.HostIDs)
	r.Reason = strings.TrimSpace(r.Reason)
	// A default left out and given are the same request; a task that cannot be
	// normalized is refused by the submission itself.
	if task, err := r.Task.Normalized(); err == nil {
		r.Task = task
	}
	if len(r.Task.Input) > 0 {
		// Re-encode so that spacing and member order do not matter.
		decoder := json.NewDecoder(bytes.NewReader(r.Task.Input))
		decoder.UseNumber()
		var input any
		if err := decoder.Decode(&input); err != nil {
			return nil, fmt.Errorf("%w: task input is not JSON", domain.ErrInvalidInput)
		}
		encoded, err := json.Marshal(input)
		if err != nil {
			return nil, fmt.Errorf("encode task input: %w", err)
		}
		r.Task.Input = encoded
	}
	canonical, err := json.Marshal(r)
	return versionedFingerprint(canonical), err
}

// The form of a fingerprint is part of what is stored, so changing it would
// refuse the right retry of a request stored before. A new form gets the next
// version, and a request is then compared in the version its key was stored with.
const fingerprintV1 = "v1:"

func versionedFingerprint(canonical []byte) []byte {
	return append([]byte(fingerprintV1), canonical...)
}

// sameFingerprint compares a stored fingerprint with that of a request. One
// stored before fingerprints had a version is JSON in the form of version 1. A
// version this build does not know is another request: nothing runs.
func sameFingerprint(stored, request []byte) bool {
	return bytes.Equal(bytes.TrimPrefix(stored, []byte(fingerprintV1)), bytes.TrimPrefix(request, []byte(fingerprintV1)))
}

func validIdempotencyKey(key string) error {
	if !resource.ValidIdempotencyKey(key) {
		return fmt.Errorf("%w: Idempotency-Key must be 1 to 128 characters of A-Z a-z 0-9 . _ : -", domain.ErrInvalidInput)
	}
	return nil
}

type idempotencyContextKey struct{}

type idempotency struct {
	key         string
	fingerprint []byte
}

// SubmitIdempotent runs submit under the caller's idempotency key. A key the
// caller already used returns that Operation without resolving targets,
// checking policy or creating anything; submit's Operation carries the key
// otherwise. A failed submit does not use the key up.
func (s *OperationService) SubmitIdempotent(ctx context.Context, principal domain.Principal, key string, request SubmitRequest,
	submit func(context.Context) (*resource.Operation, error)) (*resource.Operation, error) {
	if err := s.builder.rules.MaySubmit(principal, request.TaskRequest, request.Template != nil); err != nil {
		return nil, err
	}
	if err := validIdempotencyKey(key); err != nil {
		return nil, err
	}
	fingerprint, err := request.fingerprint()
	if err != nil {
		return nil, err
	}
	// replay returns the Operation the key created as GetOperation shows it to
	// the caller: one a scoped token cannot see is not found, and one it may
	// only read has no arguments or output. found is false when the key has no
	// Operation yet; an Operation the caller cannot see is found but not shown,
	// so the key is never reused to create another one.
	replay := func() (operation *resource.Operation, found bool, err error) {
		id, stored, err := s.operations.FindOperationByKey(ctx, principal.WorkspaceID, principal.UserID, key)
		if errors.Is(err, resource.ErrOperationNotFound) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if !sameFingerprint(stored, fingerprint) {
			return nil, true, resource.ErrIdempotencyKeyReused
		}
		operation, err = s.operations.GetOperation(ctx, principal.WorkspaceID, id)
		if errors.Is(err, resource.ErrOperationNotFound) {
			return nil, false, nil
		}
		if err != nil {
			return nil, true, err
		}
		shown, _, err := s.shownOperation(ctx, principal, operation)
		return shown, true, err
	}
	return replayOrCreate(replay, func() (*resource.Operation, error) {
		return submit(context.WithValue(ctx, idempotencyContextKey{}, idempotency{key: key, fingerprint: fingerprint}))
	})
}

// replayOrCreate returns what an idempotency key already created, or creates it.
func replayOrCreate[T any](replay func() (existing *T, found bool, err error), create func() (*T, error)) (*T, error) {
	if existing, found, err := replay(); found || err != nil {
		return existing, err
	}
	created, createErr := create()
	if createErr == nil {
		return created, nil
	}
	// A concurrent duplicate may have been stored first.
	existing, found, err := replay()
	if !found && err == nil {
		return nil, createErr
	}
	return existing, err
}

// createOperation stores a submitted Operation with the request's key, if any.
func (s *OperationService) createOperation(ctx context.Context, operation *resource.Operation) error {
	if value, ok := ctx.Value(idempotencyContextKey{}).(idempotency); ok {
		operation.IdempotencyKey, operation.RequestFingerprint = value.key, value.fingerprint
	}
	return s.operations.CreateOperation(ctx, operation)
}
