package secrets

import (
	"context"
	"errors"
	"slices"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ItemBindingReader reads the rows that allow a configuration secret to reach
// a Host.
type ItemBindingReader interface {
	ProfileBindingReader
	GetConfigPlanByOperation(context.Context, domain.WorkspaceID, resource.ID) (*resource.ConfigPlan, error)
	GetConfigPlanByApplyOperation(context.Context, domain.WorkspaceID, resource.ID) (*resource.ConfigPlan, error)
	GetConfigPlanByGateOperation(context.Context, domain.WorkspaceID, resource.ID) (*resource.ConfigPlan, error)
	GetConfigAssignment(context.Context, domain.WorkspaceID, string) (*resource.ConfigAssignment, error)
	HostAgent(context.Context, domain.WorkspaceID, string) (*resource.Agent, error)
}

// ItemAuthorizer allows the dispatcher to resolve a secret a Configuration item
// refers to, for one Host of one unfinished plan, apply or health gate Operation, only while an owner's
// acceptance of that Host still holds (ADR-079 §2, §3), for SSH and agent Hosts.
type ItemAuthorizer struct{ reader ItemBindingReader }

func NewItemAuthorizer(reader ItemBindingReader) (*ItemAuthorizer, error) {
	if reader == nil {
		return nil, errors.New("item authorizer requires a binding reader")
	}
	return &ItemAuthorizer{reader: reader}, nil
}

func (a *ItemAuthorizer) AuthorizeSecretResolution(ctx context.Context, req ResolutionRequest) error {
	if a == nil || ctx == nil || req.WorkloadID != WorkloadDispatcher || req.Purpose != PurposeConfigurationItem || req.WorkspaceID <= 0 {
		return ErrUnauthorized
	}
	hostID, hostErr := resource.ParseResourceID(req.HostID)
	operationID, operationErr := resource.ParseResourceID(req.OperationID)
	if hostErr != nil || operationErr != nil {
		return ErrUnauthorized
	}
	operation, err := a.reader.GetOperation(ctx, req.WorkspaceID, operationID)
	if err != nil || operation.IsTerminal() || !refersTo(operation.Spec.Task, req.Ref) {
		return ErrUnauthorized
	}
	index := slices.IndexFunc(operation.Spec.Targets, func(t resource.OperationTargetSpec) bool { return t.HostID == hostID })
	if index < 0 {
		return ErrUnauthorized
	}
	target := operation.Spec.Targets[index]
	if string(target.AccessProfileID) != req.AccessProfileID || target.AccessProfileRevision != req.AccessProfileRevision {
		return ErrUnauthorized
	}

	plan, err := a.plan(ctx, req.WorkspaceID, operation, hostID)
	if err != nil {
		return ErrUnauthorized
	}
	// Any change to the assignment since the plan ends the plan's authority.
	assignment, err := a.reader.GetConfigAssignment(ctx, req.WorkspaceID, string(plan.AssignmentID))
	if err != nil || assignment.ResourceVersion != plan.AssignmentVersion {
		return ErrUnauthorized
	}
	accepted := slices.IndexFunc(assignment.AcceptedHosts, func(h resource.AcceptedHost) bool { return h.HostID == hostID })
	if accepted < 0 {
		return ErrUnauthorized
	}

	host, err := a.reader.GetHost(ctx, req.WorkspaceID, hostID)
	if err != nil || host.Spec.Presence != resource.PresenceManaged || host.Metadata.Generation != target.HostGeneration ||
		host.Spec.AccessProfileID != target.AccessProfileID {
		return ErrUnauthorized
	}
	profile, err := a.reader.GetAccessProfile(ctx, req.WorkspaceID, target.AccessProfileID)
	if err != nil || profile.DeletedAt != nil {
		return ErrUnauthorized
	}
	// The accepted binding must hold for the current revision and for the one
	// the connection is made with.
	var connector resource.ConnectorKind
	for _, number := range []uint64{profile.CurrentRevision, target.AccessProfileRevision} {
		revision, err := a.reader.GetAccessProfileRevision(ctx, req.WorkspaceID, profile.ID, number)
		if err != nil || !revision.Spec.Enabled || (connector != "" && revision.Spec.Connector != connector) {
			return ErrUnauthorized
		}
		connector = revision.Spec.Connector
		var agentID string
		var epoch int64
		switch connector {
		case resource.ConnectorSSH:
		case resource.ConnectorAgent:
			agent, err := a.reader.HostAgent(ctx, req.WorkspaceID, string(hostID))
			if err != nil {
				return ErrUnauthorized
			}
			agentID, epoch = agent.ID, agent.BindingEpoch
		default:
			return ErrUnauthorized
		}
		binding, err := resource.HostBinding(host, revision, agentID, epoch)
		if err != nil || binding != assignment.AcceptedHosts[accepted].Binding {
			return ErrUnauthorized
		}
	}
	return nil
}

// plan returns the plan the Operation observes or applies, or whose rollout or
// workflow run it checks, if it covers the Host. A plan names its observing Operation per Host;
// an apply or a health gate may only reach a Host the plan was allowed to send
// to.
func (a *ItemAuthorizer) plan(ctx context.Context, workspaceID domain.WorkspaceID, operation *resource.Operation, hostID resource.ID) (*resource.ConfigPlan, error) {
	apply := operation.Spec.Task.Name == agentv1.TaskConfigApply
	gate := !apply && (operation.OwnerKind == resource.RolloutOwnerKind || operation.OwnerKind == resource.WorkflowRunOwnerKind)
	read := a.reader.GetConfigPlanByOperation
	switch {
	case apply:
		read = a.reader.GetConfigPlanByApplyOperation
	case gate:
		read = a.reader.GetConfigPlanByGateOperation
	}
	plan, err := read(ctx, workspaceID, operation.ID)
	if err != nil || !slices.ContainsFunc(plan.Hosts, func(h resource.ConfigPlanHost) bool {
		return h.Target.HostID == hostID && h.Excluded == "" && (apply || gate || h.OperationID == operation.ID)
	}) {
		return nil, ErrUnauthorized
	}
	return plan, nil
}

// refersTo says the task is a configuration task with an item that refers to
// exactly this secret version.
func refersTo(task resource.TaskSpec, ref Ref) bool {
	if task.Name != agentv1.TaskConfigObserve && task.Name != agentv1.TaskConfigApply {
		return false
	}
	input, err := configv1.DecodeTaskInput(task.Input, task.Name == agentv1.TaskConfigApply)
	if err != nil {
		return false
	}
	refs, _, err := resource.TaskSecretRefs(input.Items)
	return err == nil && slices.ContainsFunc(refs, func(r configv1.SecretRef) bool {
		return r.ID == ref.ID && r.Version > 0 && uint64(r.Version) == ref.Version
	})
}
