package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// SubmitRequest is what an idempotency key stands for: the run or capability
// and the Hosts as the caller named them. The previewed targets hash and
// environment confirmations are not part of it (ADR-072 §1).
type SubmitRequest struct {
	HostIDs    []resource.ID            `json:"hostIds,omitempty"`
	Targets    *domain.TargetRule       `json:"targets,omitempty"`
	Run        *resource.RunSpec        `json:"run,omitempty"`
	Capability *resource.CapabilitySpec `json:"capability,omitempty"`
}

func (r SubmitRequest) fingerprint() ([]byte, error) {
	r.HostIDs = slices.Clone(r.HostIDs)
	slices.Sort(r.HostIDs)
	if r.Capability != nil && len(r.Capability.Input) > 0 {
		// Re-encode so that spacing and member order do not matter.
		decoder := json.NewDecoder(bytes.NewReader(r.Capability.Input))
		decoder.UseNumber()
		var input any
		if err := decoder.Decode(&input); err != nil {
			return nil, fmt.Errorf("%w: capability input is not JSON", domain.ErrInvalidInput)
		}
		encoded, err := json.Marshal(input)
		if err != nil {
			return nil, fmt.Errorf("encode capability input: %w", err)
		}
		capability := *r.Capability
		capability.Input = encoded
		r.Capability = &capability
	}
	return json.Marshal(r)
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
func (s *ManagedResourceService) SubmitIdempotent(ctx context.Context, principal domain.Principal, key string, request SubmitRequest,
	submit func(context.Context) (*resource.Operation, error)) (*resource.Operation, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	if !resource.ValidIdempotencyKey(key) {
		return nil, fmt.Errorf("%w: Idempotency-Key must be 1 to 128 characters of A-Z a-z 0-9 . _ : -", domain.ErrInvalidInput)
	}
	repository, ok := s.operations.(resource.IdempotencyRepository)
	if !ok {
		return nil, fmt.Errorf("%w: this server cannot honor an Idempotency-Key", domain.ErrInvalidInput)
	}
	fingerprint, err := request.fingerprint()
	if err != nil {
		return nil, err
	}
	// replay returns the Operation the key created, or ErrOperationNotFound.
	replay := func() (*resource.Operation, error) {
		id, stored, err := repository.FindOperationByKey(ctx, principal.WorkspaceID, principal.UserID, key)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(stored, fingerprint) {
			return nil, resource.ErrIdempotencyKeyReused
		}
		return s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	}
	operation, err := replay()
	if !errors.Is(err, resource.ErrOperationNotFound) {
		return operation, err
	}
	operation, submitErr := submit(context.WithValue(ctx, idempotencyContextKey{}, idempotency{key: key, fingerprint: fingerprint}))
	if submitErr == nil {
		return operation, nil
	}
	// A concurrent duplicate may have stored the Operation first.
	existing, err := replay()
	if errors.Is(err, resource.ErrOperationNotFound) {
		return nil, submitErr
	}
	return existing, err
}

// createOperation stores a submitted Operation with the request's key, if any.
func (s *ManagedResourceService) createOperation(ctx context.Context, operation *resource.Operation) error {
	if value, ok := ctx.Value(idempotencyContextKey{}).(idempotency); ok {
		operation.IdempotencyKey, operation.RequestFingerprint = value.key, value.fingerprint
	}
	return s.operations.CreateOperation(ctx, operation)
}
