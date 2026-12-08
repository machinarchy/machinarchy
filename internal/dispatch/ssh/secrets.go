package ssh

import (
	"context"
	"encoding/json"
	"errors"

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
const (
	errorClassSecretDenied      = "secret_access_denied"
	errorClassSecretUnavailable = "secret_unavailable"
	errorClassAuditUnavailable  = "audit_unavailable"
)

// taskSecrets is what one dispatch of a configuration task sends and needs to
// read the answer safely. Wipe it after use.
type taskSecrets struct {
	// input is the task input to sign, with a binding per value.
	input json.RawMessage
	// line is the values, sent apart from the input; nil when there is none.
	line []byte
	// backed are the items that refer to a secret.
	backed map[string]bool
	values [][]byte
}

func (s *taskSecrets) wipe() {
	clear(s.line)
	for _, value := range s.values {
		clear(value)
	}
}

// bindSecrets resolves, for this Host alone, the secrets the items refer to and
// binds each to the input with a fresh salt (ADR-079 §3). A refused resolution
// fails the target with the class returned. A value that cannot be read is left
// out, so the Host refuses its items and runs the others.
func (a *Adapter) bindSecrets(ctx context.Context, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision) (*taskSecrets, string) {
	op := d.Operation
	bound := &taskSecrets{input: op.Spec.Task.Input}
	input, err := configv1.DecodeTaskInput(op.Spec.Task.Input, op.Spec.Task.Name == agentv1.TaskConfigApply)
	if err != nil {
		return nil, "invalid_input"
	}
	refs, backed, err := resource.TaskSecretRefs(input.Items)
	if err != nil {
		// Revisions are validated when written; never guess what is secret.
		return nil, "invalid_input"
	}
	if len(refs) == 0 {
		return bound, ""
	}
	bound.backed = backed
	auditor, ok := a.sink.Operations.(resource.SecretResolutionAuditor)
	if a.deps.ItemSecrets == nil || !ok {
		return nil, errorClassSecretUnavailable
	}
	var values []configv1.SecretValue
	total := 0
	fail := func(class string) (*taskSecrets, string) {
		bound.wipe()
		return nil, class
	}
	for _, ref := range refs {
		value, err := a.deps.ItemSecrets.Resolve(ctx, secrets.ResolutionRequest{WorkloadID: secrets.WorkloadDispatcher,
			Ref: secrets.Ref{ID: ref.ID, Version: uint64(max(ref.Version, 0))}, Purpose: secrets.PurposeConfigurationItem,
			WorkspaceID: host.Metadata.WorkspaceID, AccessProfileID: string(revision.ProfileID), AccessProfileRevision: revision.Revision,
			HostID: string(host.Metadata.ID), OperationID: string(op.ID)})
		if errors.Is(err, secrets.ErrUnauthorized) {
			return fail(errorClassSecretDenied)
		}
		if err != nil {
			a.sink.Logger.Warn("configuration secret cannot be read", "operation_id", op.ID, "host_id", host.Metadata.ID, "secret_id", ref.ID, "error", err)
			continue
		}
		bound.values = append(bound.values, value)
		if len(value) == 0 || len(value) > configv1.MaxSecretValueBytes || total+len(value) > configv1.MaxSecretsBytes {
			a.sink.Logger.Warn("configuration secret is too large to send", "operation_id", op.ID, "host_id", host.Metadata.ID, "secret_id", ref.ID)
			continue
		}
		total += len(value)
		if err := auditor.AuditSecretResolution(ctx, host.Metadata.WorkspaceID, ref.ID, ref.Version, host.Metadata.ID, op.ID); err != nil {
			a.sink.Logger.Warn("audit of a secret resolution failed", "operation_id", op.ID, "host_id", host.Metadata.ID, "error", err)
			return fail(errorClassAuditUnavailable)
		}
		binding, err := configv1.BindSecret(ref, value)
		if err != nil {
			return fail(errorClassSecretUnavailable)
		}
		input.Secrets = append(input.Secrets, binding)
		values = append(values, configv1.SecretValue{ID: ref.ID, Version: ref.Version, Value: value})
	}
	if len(values) == 0 {
		return bound, ""
	}
	if bound.line, err = configv1.EncodeSecretValues(values); err != nil {
		return fail(errorClassSecretUnavailable)
	}
	if bound.input, err = json.Marshal(input); err != nil || len(bound.input) > agentv1.MaxOperationInput {
		return fail("invalid_input")
	}
	return bound, ""
}
