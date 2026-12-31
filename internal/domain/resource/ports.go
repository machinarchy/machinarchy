package resource

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// The composite ports name everything one consumer needs from a store, so a
// store that lacks a capability fails to compile instead of refusing calls at
// run time.

// HostStore is what the application service and the process wiring need from
// Host persistence.
type HostStore interface {
	HostRepository
	HostFactsRepository
	HostFactsHistoryRepository
	HostPackagesRepository
	HostGroupRepository
	HostRelationshipRepository
	HostExecutorRepository
	HostRootExecutorRepository
	HostAllowListRepository
	ConfigurationRepository
	ConfigPolicyRepository
	ConfigRolloutRepository
	ConfigReconciliationRepository
	ConfigFindingRepository
	ConfigEnforcementRepository
	ConfigStandingApprovalRepository
	ConfigEnforcementPauseRepository
	ConfigCatalogRepository
	// RequestHostRecheck asks for a Host to be reconciled soon.
	RequestHostRecheck(ctx context.Context, workspaceID domain.WorkspaceID, id ID, reason string) error
}

// ApplicationOperationStore is what the application service needs from
// Operation persistence.
type ApplicationOperationStore interface {
	OperationRepository
	OperationViewReader
	OperationApprovalRepository
	OperationExportRecorder
	ExecutorLinesRecorder
	IdempotencyRepository
	ScheduleRepository
	ScheduleFiringRepository
	WorkflowRepository
	WorkflowRunRepository
	RunTemplateRepository
	ImportRepository
}

// DispatchStore is what the dispatcher needs from Operation persistence.
type DispatchStore interface {
	OperationStore
	DispatchRepository
	DetachedTargetRepository
	TargetAttemptRepository
	CapabilityRepository
	HostFactsRepository
	HostRootExecutorRepository
	HostAllowListRepository
	ConfigCatalogRepository
	SecretResolutionAuditor
	ExecutorPrepareAuditor
}
