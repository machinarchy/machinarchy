package bootstrap

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Read-only bindings that let the secret and profile authorizers reach the
// stores they need (split from runtime.go).

type runtimeProfileBindings struct {
	profiles   resource.AccessProfileRepository
	hosts      resource.HostRepository
	operations interface {
		resource.OperationRepository
		resource.OperationTargetReader
	}
}

// runtimeItemBindings adds what authorizes a configuration secret.
type runtimeItemBindings struct {
	runtimeProfileBindings
	configurations resource.ConfigurationRepository
	agents         interface {
		HostAgent(context.Context, domain.WorkspaceID, string) (*resource.Agent, error)
	}
}

func (b runtimeItemBindings) HostAgent(ctx context.Context, workspace domain.WorkspaceID, hostID string) (*resource.Agent, error) {
	return b.agents.HostAgent(ctx, workspace, hostID)
}

func (b runtimeItemBindings) GetConfigPlanByOperation(ctx context.Context, workspace domain.WorkspaceID, operationID resource.ID) (*resource.ConfigPlan, error) {
	return b.configurations.GetConfigPlanByOperation(ctx, workspace, operationID)
}
func (b runtimeItemBindings) GetConfigPlanByGateOperation(ctx context.Context, workspace domain.WorkspaceID, operationID resource.ID) (*resource.ConfigPlan, error) {
	return b.configurations.GetConfigPlanByGateOperation(ctx, workspace, operationID)
}

func (b runtimeItemBindings) GetConfigPlanByApplyOperation(ctx context.Context, workspace domain.WorkspaceID, operationID resource.ID) (*resource.ConfigPlan, error) {
	return b.configurations.GetConfigPlanByApplyOperation(ctx, workspace, operationID)
}
func (b runtimeItemBindings) GetConfigAssignment(ctx context.Context, workspace domain.WorkspaceID, ref string) (*resource.ConfigAssignment, error) {
	return b.configurations.GetConfigAssignment(ctx, workspace, ref)
}

func (b runtimeProfileBindings) GetAccessProfile(ctx context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	return b.profiles.GetAccessProfile(ctx, workspace, id)
}
func (b runtimeProfileBindings) GetAccessProfileRevision(ctx context.Context, workspace domain.WorkspaceID, id resource.ID, revision uint64) (*resource.AccessProfileRevision, error) {
	return b.profiles.GetAccessProfileRevision(ctx, workspace, id, revision)
}
func (b runtimeProfileBindings) GetHost(ctx context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	return b.hosts.GetHost(ctx, workspace, id)
}
func (b runtimeProfileBindings) GetOperation(ctx context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	return b.operations.GetOperation(ctx, workspace, id)
}

// GetOperationTarget lets the authorizer read one target row
// (resource.OperationTargetReader).
func (b runtimeProfileBindings) GetOperationTarget(ctx context.Context, workspace domain.WorkspaceID, operationID, hostID resource.ID) (resource.OperationState, resource.OperationTargetSpec, error) {
	return b.operations.GetOperationTarget(ctx, workspace, operationID, hostID)
}
