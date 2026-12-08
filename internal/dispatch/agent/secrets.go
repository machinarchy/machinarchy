package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// CommandSecrets is how secret references of configuration tasks reach agent
// Hosts (ADR-079 §3, §4). The command row keeps references only: the signed
// command binds the values when it is sent, the agent asks for them, and its
// result is masked for them. It holds no state, so any replica may do each.
type CommandSecrets struct {
	secrets    core.ItemSecrets
	authorizer secrets.ResolutionAuthorizer
	auditor    resource.SecretResolutionAuditor
	logger     *slog.Logger
}

var _ agentgateway.CommandSecrets = (*CommandSecrets)(nil)

// NewCommandSecrets requires every dependency.
func NewCommandSecrets(resolver core.ItemSecrets, authorizer secrets.ResolutionAuthorizer,
	auditor resource.SecretResolutionAuditor, logger *slog.Logger) (*CommandSecrets, error) {
	if resolver == nil || authorizer == nil || auditor == nil || logger == nil {
		return nil, errors.New("agent secrets require a resolver, an authorizer, an auditor and a logger")
	}
	return &CommandSecrets{secrets: resolver, authorizer: authorizer, auditor: auditor, logger: logger}, nil
}

// taskRefs returns what a configuration task refers to; other tasks refer to
// nothing.
func taskRefs(task resource.TaskSpec) ([]configv1.SecretRef, map[string]bool, error) {
	if task.Name != agentv1.TaskConfigObserve && task.Name != agentv1.TaskConfigApply {
		return nil, nil, nil
	}
	input, err := configv1.DecodeTaskInput(task.Input, task.Name == agentv1.TaskConfigApply)
	if err != nil {
		return nil, nil, errors.New("read a configuration task")
	}
	return resource.TaskSecretRefs(input.Items)
}

// request describes a resolution for the Host, without the secret version.
func request(op *resource.Operation, hostID resource.ID) (secrets.ResolutionRequest, bool) {
	index := slices.IndexFunc(op.Spec.Targets, func(t resource.OperationTargetSpec) bool { return t.HostID == hostID })
	if index < 0 {
		return secrets.ResolutionRequest{}, false
	}
	target := op.Spec.Targets[index]
	return secrets.ResolutionRequest{WorkloadID: secrets.WorkloadDispatcher, Purpose: secrets.PurposeConfigurationItem,
		WorkspaceID: op.WorkspaceID, AccessProfileID: string(target.AccessProfileID), AccessProfileRevision: target.AccessProfileRevision,
		HostID: string(hostID), OperationID: string(op.ID)}, true
}

// check says, without reading a value, why the Host may not be sent the task;
// "" when it may.
func (c *CommandSecrets) check(ctx context.Context, op *resource.Operation, hostID resource.ID) string {
	refs, _, err := taskRefs(op.Spec.Task)
	if err != nil {
		return "invalid_input"
	}
	if len(refs) == 0 {
		return ""
	}
	if c == nil {
		return core.ErrorClassSecretUnavailable
	}
	asked, ok := request(op, hostID)
	if !ok {
		return core.ErrorClassSecretDenied
	}
	for _, ref := range refs {
		asked.Ref = secrets.Ref{ID: ref.ID, Version: uint64(max(ref.Version, 0))}
		if err := c.authorizer.AuthorizeSecretResolution(ctx, asked); err != nil {
			return core.ErrorClassSecretDenied
		}
	}
	return ""
}

func (c *CommandSecrets) bind(ctx context.Context, op *resource.Operation, hostID resource.ID) (*core.TaskSecrets, string) {
	asked, ok := request(op, hostID)
	if !ok {
		return nil, core.ErrorClassSecretDenied
	}
	return core.BindTaskSecrets(ctx, core.SecretDispatch{Secrets: c.secrets, Auditor: c.auditor, Logger: c.logger, Request: asked}, op.Spec.Task)
}

// Input implements agentgateway.CommandSecrets.
func (c *CommandSecrets) Input(ctx context.Context, op *resource.Operation, hostID resource.ID) (json.RawMessage, bool, error) {
	refs, _, err := taskRefs(op.Spec.Task)
	if err != nil {
		return nil, false, nil
	}
	if len(refs) == 0 {
		return op.Spec.Task.Input, true, nil
	}
	bound, class := c.bind(ctx, op, hostID)
	switch class {
	case "":
	case core.ErrorClassAuditUnavailable:
		return nil, false, errors.New(class) // offered again
	default:
		c.logger.Warn("agent command with secrets not sent", "operation_id", op.ID, "host_id", hostID, "class", class)
		return nil, false, nil
	}
	defer bound.Wipe()
	return bound.Input, true, nil
}

// Values implements agentgateway.CommandSecrets. The bindings of this reading
// are discarded: the agent checks the values against those it was signed.
func (c *CommandSecrets) Values(ctx context.Context, op *resource.Operation, hostID resource.ID) ([]byte, error) {
	bound, class := c.bind(ctx, op, hostID)
	switch class {
	case "":
	case core.ErrorClassSecretDenied:
		return nil, agentgateway.ErrNotAuthorized
	default:
		return nil, agentgateway.ErrSecretsUnavailable
	}
	line := append([]byte(nil), bound.Line...)
	bound.Wipe()
	if len(line) == 0 {
		return nil, agentgateway.ErrSecretsUnavailable
	}
	return line, nil
}

// sanitize rewrites the result of a task that refers to secrets, masking as
// for an SSH Host. When a value cannot be read again, no free text is kept.
func (c *CommandSecrets) sanitize(ctx context.Context, op *resource.Operation, hostID resource.ID, result *agentv1.Result) {
	refs, backed, err := taskRefs(op.Spec.Task)
	if err == nil && len(refs) == 0 {
		return
	}
	masker := resource.WithholdingMasker()
	if err == nil && c != nil {
		if bound, class := c.bind(ctx, op, hostID); class == "" {
			defer bound.Wipe()
			if !bound.Missing {
				masker = hostaccess.NewValuesMasker(bound.Values)
				defer masker.Wipe()
			}
		}
	}
	code := []byte(result.Code)
	masker.Mask(code)
	result.Code = string(code)
	if len(result.Output) == 0 {
		return
	}
	output, sanitizeErr := resource.SanitizeConfigOutput(result.Output, backed, masker)
	if err != nil || sanitizeErr != nil {
		// Never stored: it may hold anything.
		result.Output = nil
		if result.Status == agentv1.StatusSucceeded {
			result.Status, result.Code = agentv1.StatusFailed, "invalid_result"
		}
		return
	}
	result.Output = output
}

// sanitizeResult applies sanitize by the stored task, never by what the agent
// says it ran. It returns that task, nil when its Operation is gone.
func (a *Adapter) sanitizeResult(ctx context.Context, c resource.AgentCommand, result *agentv1.Result) (*resource.TaskSpec, error) {
	op, err := a.sink.Operations.GetOperation(ctx, c.WorkspaceID, c.OperationID)
	if errors.Is(err, resource.ErrOperationNotFound) {
		result.Output = nil
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the Operation of a result: %w", err)
	}
	a.deps.Secrets.sanitize(ctx, op, c.HostID, result)
	return &op.Spec.Task, nil
}
