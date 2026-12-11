package core

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// ItemSecrets resolves the secrets Configuration items refer to. It authorizes
// every request against the stored acceptance (ADR-079 §2).
type ItemSecrets interface {
	Resolve(context.Context, secrets.ResolutionRequest) ([]byte, error)
}

// Error classes of a target that was sent nothing because of its secrets.
const ()

// SecretDispatch is what resolving the secrets of one Host's task needs.
type SecretDispatch struct {
	Secrets ItemSecrets
	Auditor resource.SecretResolutionAuditor
	Logger  *slog.Logger
	// Request holds everything but the secret version.
	Request secrets.ResolutionRequest
}

// TaskSecrets is what one dispatch of a configuration task sends and needs to
// read the answer safely. Wipe it after use.
type TaskSecrets struct {
	// Input is the task input to sign, with a binding per value.
	Input json.RawMessage
	// Line is the values, sent apart from the input; nil when there is none.
	Line []byte
	// Backed are the items that refer to a secret.
	Backed map[string]bool
	Values [][]byte
	// Missing says that a referenced value could not be read.
	Missing bool
}

// Wipe zeroes the values.
func (s *TaskSecrets) Wipe() {
	clear(s.Line)
	for _, value := range s.Values {
		clear(value)
	}
}

// BindTaskSecrets resolves, for one Host alone, the secrets the items refer to
// and binds each to the input with a fresh salt (ADR-079 §3). Every value read
// is audited. A refused resolution fails with the class returned. A value that
// cannot be read is left out, so the Host refuses its items and runs the others.
func BindTaskSecrets(ctx context.Context, d SecretDispatch, task resource.TaskSpec) (*TaskSecrets, resource.ErrorClass) {
	bound := &TaskSecrets{Input: task.Input}
	input, err := configv1.DecodeTaskInput(task.Input, task.Name == agentv1.TaskConfigApply)
	if err != nil {
		return nil, resource.ErrorClassInvalidInput
	}
	refs, backed, err := resource.TaskSecretRefs(input.Items)
	if err != nil {
		// Revisions are validated when written; never guess what is secret.
		return nil, resource.ErrorClassInvalidInput
	}
	if len(refs) == 0 {
		return bound, ""
	}
	bound.Backed = backed
	if d.Secrets == nil || d.Auditor == nil {
		return nil, resource.ErrorClassSecretUnavailable
	}
	var values []configv1.SecretValue
	total := 0
	fail := func(class resource.ErrorClass) (*TaskSecrets, resource.ErrorClass) {
		bound.Wipe()
		return nil, class
	}
	log := d.Logger.With("operation_id", d.Request.OperationID, "host_id", d.Request.HostID)
	for _, ref := range refs {
		request := d.Request
		request.Ref = secrets.Ref{ID: ref.ID, Version: uint64(max(ref.Version, 0))}
		value, err := d.Secrets.Resolve(ctx, request)
		if errors.Is(err, secrets.ErrUnauthorized) {
			return fail(resource.ErrorClassSecretDenied)
		}
		if err != nil {
			log.Warn("configuration secret cannot be read", "secret_id", ref.ID, "error", err)
			bound.Missing = true
			continue
		}
		bound.Values = append(bound.Values, value)
		if len(value) == 0 || len(value) > configv1.MaxSecretValueBytes || total+len(value) > configv1.MaxSecretsBytes {
			log.Warn("configuration secret is too large to send", "secret_id", ref.ID)
			continue
		}
		total += len(value)
		if err := d.Auditor.AuditSecretResolution(ctx, resource.AuditSecretResolutionCommand{
			WorkspaceID: request.WorkspaceID,
			SecretID:    ref.ID,
			Version:     ref.Version,
			HostID:      resource.ID(request.HostID),
			OperationID: resource.ID(request.OperationID),
		}); err != nil {
			log.Warn("audit of a secret resolution failed", "error", err)
			return fail(resource.ErrorClassAuditUnavailable)
		}
		binding, err := configv1.BindSecret(ref, value)
		if err != nil {
			return fail(resource.ErrorClassSecretUnavailable)
		}
		input.Secrets = append(input.Secrets, binding)
		values = append(values, configv1.SecretValue{ID: ref.ID, Version: ref.Version, Value: value})
	}
	if len(values) == 0 {
		return bound, ""
	}
	if bound.Line, err = configv1.EncodeSecretValues(values); err != nil {
		return fail(resource.ErrorClassSecretUnavailable)
	}
	if bound.Input, err = json.Marshal(input); err != nil || len(bound.Input) > agentv1.MaxOperationInput {
		return fail(resource.ErrorClassInvalidInput)
	}
	return bound, ""
}
