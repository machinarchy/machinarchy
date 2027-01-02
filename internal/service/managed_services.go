package service

import (
	"crypto"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// ManagedResourceService composes the authenticated application use cases for
// canonical managed resources: one service per aggregate, built together so they
// share their stores and policies. It declares no methods of its own; callers
// that need only a part depend on a narrow interface or on that service.
type ManagedResourceService struct {
	*runRules
	*targetResolver
	*inventoryScope
	*operationBuilder
	*actorDirectory
	*configReader
	*policyGate
	*approverRule
	*HostService
	*AccessProfileService
	*JoinTokenService
	*HostGroupService
	*HostPrepareService
	*OperationService
	*ScheduleService
	*ConfigurationService
	*ConfigAssignmentService
	*ConfigPlanService
	*ConfigApplyService
	*ConfigRolloutService
	*ConfigDriftService
	*ConfigEnforcementService
	*ConfigCatalogService
	*ConfigPolicyService
	*ConfigReportService
	*WorkflowService
	*RunTemplateService
	*WorkflowRunService
	*WorkflowStepService
	*ImportService
}

// runRules is the policy every way of starting a run obeys.
type runRules struct {
	approval domain.RunApprovalPolicy
	policy   func() domain.ExecutionPolicy
	clock    func() time.Time // decides approval expiry and schedule firings
}

// now is the time of a decision, in UTC.
func (s *runRules) now() time.Time { return s.clock().UTC() }

// targetResolver turns a target rule into Hosts.
type targetResolver struct {
	environments EnvironmentNames
	facts        factsStore
	groups       resource.HostGroupRepository
	hosts        resource.HostStore
	packages     resource.HostPackagesRepository
}

// inventoryScope resolves Host and environment references and guards protected environments.
type inventoryScope struct {
	environments EnvironmentNames
	hosts        resource.HostStore
}

// operationBuilder builds the targets and Operations every run is made of.
type operationBuilder struct {
	rules    *runRules
	scope    *inventoryScope
	hosts    resource.HostStore
	profiles resource.AccessProfileRepository
	agents   AgentBindings // nil: no agent gateway
	// approvers says whether anybody could approve a run that asks by choice.
	approvers *approverRule
}

// actorDirectory rebuilds who a stored actor is now.
type actorDirectory struct {
	identities   ScheduleIdentities                // set where schedules fire
	memberRoles  domain.MemberEnvironmentRoleStore // nil: no environment roles
	environments EnvironmentNames
	hosts        resource.HostStore
}

// configReader is the read side of Configurations that the config services share.
type configReader struct {
	agentBindings  AgentBindings
	configurations resource.ConfigurationRepository
	operations     resource.ApplicationOperationStore
	profiles       resource.AccessProfileRepository
	itemKeys       *revisionKeyCache
	scope          *inventoryScope
}

// policyGate applies Config Policies to what is about to run.
type policyGate struct {
	reader         *configReader
	configPolicies resource.ConfigPolicyRepository
	configurations resource.ConfigurationRepository
	hosts          resource.HostStore
}

// HostService holds the use cases of Hosts and their relationships.
type HostService struct {
	targets       *targetResolver
	scope         *inventoryScope
	checker       HostChecker
	checking      sync.Map // resource.ID of Hosts with a check in flight
	factHistory   factsStore
	hosts         resource.HostStore
	inventory     resource.HostPackagesRepository
	profiles      resource.AccessProfileRepository
	relationships resource.HostRelationshipRepository
	targetPolicy  func() netpolicy.Policy
	agentTrust    resource.AgentTrustStore // nil: no agents
}

// AccessProfileService holds the use cases of Access Profiles.
type AccessProfileService struct {
	profiles     resource.AccessProfileRepository
	secretReader SecretReferenceReader
}

// HostGroupService holds the use cases of Host Groups.
type HostGroupService struct {
	targets *targetResolver
	store   resource.HostGroupRepository
}

// OperationService submits, reads and decides Operations.
type OperationService struct {
	approvers    *approverRule
	scope        *inventoryScope
	targets      *targetResolver
	builder      *operationBuilder
	applyService *ConfigApplyService
	actors       *actorDirectory
	operations   resource.ApplicationOperationStore
	followed     followedRuns
}

// ScheduleService manages schedules and fires them.
type ScheduleService struct {
	rules      *runRules
	targets    *targetResolver
	builder    *operationBuilder
	actors     *actorDirectory
	identities ScheduleIdentities // set where schedules fire
	schedules  scheduleStore
}

// ConfigurationService holds the use cases of Configurations and their revisions.
type ConfigurationService struct {
	reader         *configReader
	configurations resource.ConfigurationRepository
	secretReader   SecretReferenceReader
}

// ConfigAssignmentService manages assignments, their promotion and rollback.
type ConfigAssignmentService struct {
	targets              *targetResolver
	scope                *inventoryScope
	reader               *configReader
	actors               *actorDirectory
	configurationService *ConfigurationService
	planService          *ConfigPlanService
	enforcementService   *ConfigEnforcementService
	catalogs             resource.ConfigCatalogRepository
	configurations       resource.ConfigurationRepository
	enforcements         resource.ConfigEnforcementRepository
	hosts                resource.HostStore
	reconciliations      resource.ConfigReconciliationRepository
	standing             resource.ConfigStandingApprovalRepository
	profiles             resource.AccessProfileRepository
}

// ConfigPlanService makes and shows config plans.
type ConfigPlanService struct {
	rules          *runRules
	targets        *targetResolver
	builder        *operationBuilder
	reader         *configReader
	configPolicies resource.ConfigPolicyRepository
	configurations resource.ConfigurationRepository
	hosts          resource.HostStore
	relationships  resource.HostRelationshipRepository
}

// ConfigApplyService applies reviewed plans.
type ConfigApplyService struct {
	actors         *actorDirectory
	rules          *runRules
	targets        *targetResolver
	builder        *operationBuilder
	reader         *configReader
	gate           *policyGate
	planService    *ConfigPlanService
	configurations resource.ConfigurationRepository
	operations     resource.ApplicationOperationStore
	rollouts       resource.ConfigRolloutRepository
	workflowRuns   resource.WorkflowRunRepository
}

// ConfigRolloutService starts, controls and steps batched rollouts (ADR-085).
type ConfigRolloutService struct {
	approvers      *approverRule
	rules          *runRules
	targets        *targetResolver
	scope          *inventoryScope
	builder        *operationBuilder
	actors         *actorDirectory
	reader         *configReader
	gate           *policyGate
	planService    *ConfigPlanService
	applyService   *ConfigApplyService
	configurations resource.ConfigurationRepository
	hosts          resource.HostStore
	identities     ScheduleIdentities // set where schedules fire
	operations     resource.ApplicationOperationStore
	rollouts       resource.ConfigRolloutRepository
}

// ConfigDriftService checks assignments for drift and shows it.
type ConfigDriftService struct {
	targets            *targetResolver
	actors             *actorDirectory
	reader             *configReader
	planService        *ConfigPlanService
	enforcementService *ConfigEnforcementService
	catalogs           resource.ConfigCatalogRepository
	configurations     resource.ConfigurationRepository
	enforcements       resource.ConfigEnforcementRepository
	hosts              resource.HostStore
	identities         ScheduleIdentities // set where drift is checked
	reconciliations    resource.ConfigReconciliationRepository
	// findings records what each check found, for retention (ADR-119).
	findings resource.ConfigFindingRepository
}

// ConfigEnforcementService decides, approves and pauses enforce mode.
type ConfigEnforcementService struct {
	approvers         *approverRule
	rules             *runRules
	targets           *targetResolver
	actors            *actorDirectory
	reader            *configReader
	gate              *policyGate
	assignmentService *ConfigAssignmentService
	applyService      *ConfigApplyService
	configurations    resource.ConfigurationRepository
	enforcements      resource.ConfigEnforcementRepository
	environments      EnvironmentNames
	hosts             resource.HostStore
	identities        ScheduleIdentities // set where schedules fire
	pauses            resource.ConfigEnforcementPauseRepository
	reconciliations   resource.ConfigReconciliationRepository
	standing          resource.ConfigStandingApprovalRepository
}

// ConfigCatalogService issues agent-local convergence catalogs.
type ConfigCatalogService struct {
	targets            *targetResolver
	actors             *actorDirectory
	reader             *configReader
	gate               *policyGate
	planService        *ConfigPlanService
	enforcementService *ConfigEnforcementService
	agentBindings      AgentBindings
	catalogSigner      crypto.Signer
	catalogs           resource.ConfigCatalogRepository
	configurations     resource.ConfigurationRepository
	enforcements       resource.ConfigEnforcementRepository
	identities         ScheduleIdentities // set where schedules fire
	standing           resource.ConfigStandingApprovalRepository
}

// ConfigPolicyService holds the use cases of Config Policies.
type ConfigPolicyService struct {
	targets        *targetResolver
	scope          *inventoryScope
	reader         *configReader
	configPolicies resource.ConfigPolicyRepository
	configurations resource.ConfigurationRepository
}

// ConfigReportService explains configuration state: compliance, explanations and provenance.
type ConfigReportService struct {
	targets         *targetResolver
	reader          *configReader
	driftService    *ConfigDriftService
	auditTrail      domain.AuditStore // nil where explain shows no audit events
	configurations  resource.ConfigurationRepository
	hostFacts       factsStore
	hosts           resource.HostStore
	operations      resource.ApplicationOperationStore
	reconciliations resource.ConfigReconciliationRepository
	members         memberDirectory // nil: versions name nobody
}

// WorkflowService holds the use cases of Workflows and their versions.
type WorkflowService struct {
	rules     *runRules
	workflows resource.WorkflowRepository
}

// RunTemplateService holds the use cases of run templates.
type RunTemplateService struct {
	templates resource.RunTemplateRepository
}

// WorkflowRunService starts, controls and shows workflow runs.
type WorkflowRunService struct {
	approvers       *approverRule
	rules           *runRules
	targets         *targetResolver
	scope           *inventoryScope
	builder         *operationBuilder
	gate            *policyGate
	workflowService *WorkflowService
	stepService     *WorkflowStepService
	hosts           resource.HostStore
	identities      ScheduleIdentities // set where schedules fire
	workflowRuns    resource.WorkflowRunRepository
	workflows       resource.WorkflowRepository
}

// WorkflowStepService advances workflow runs (ADR-088).
type WorkflowStepService struct {
	rules           *runRules
	targets         *targetResolver
	builder         *operationBuilder
	actors          *actorDirectory
	reader          *configReader
	gate            *policyGate
	planService     *ConfigPlanService
	applyService    *ConfigApplyService
	workflowService *WorkflowService
	runService      *WorkflowRunService
	configurations  resource.ConfigurationRepository
	identities      ScheduleIdentities // set where schedules fire
	operations      resource.ApplicationOperationStore
	pauses          resource.ConfigEnforcementPauseRepository
	workflowRuns    resource.WorkflowRunRepository
	workflows       resource.WorkflowRepository
}

// compose builds every service from deps and connects them.
func compose(deps ManagedResourceDeps) *ManagedResourceService {
	s := &ManagedResourceService{
		runRules:         &runRules{approval: withApprovalTTL(deps.RunApproval), policy: deps.ExecutionPolicy, clock: time.Now},
		targetResolver:   &targetResolver{environments: deps.Environments, facts: deps.Hosts, groups: deps.Hosts, hosts: deps.Hosts, packages: deps.Hosts},
		inventoryScope:   &inventoryScope{environments: deps.Environments, hosts: deps.Hosts},
		operationBuilder: &operationBuilder{hosts: deps.Hosts, profiles: deps.Profiles, agents: deps.AgentBindings},
		actorDirectory:   &actorDirectory{identities: deps.Identities, memberRoles: deps.MemberRoles, environments: deps.Environments, hosts: deps.Hosts},
		configReader: &configReader{agentBindings: deps.AgentBindings, configurations: deps.Hosts, operations: deps.Operations, profiles: deps.Profiles,
			itemKeys: newRevisionKeyCache(maxCachedItemKeys)},
		policyGate:           &policyGate{configPolicies: deps.Hosts, configurations: deps.Hosts, hosts: deps.Hosts},
		approverRule:         &approverRule{memberGrants: deps.MemberGrants, fresh: deps.FreshCodes, notices: deps.ConfirmationNotices},
		HostService:          &HostService{checker: deps.HostChecker, factHistory: deps.Hosts, hosts: deps.Hosts, inventory: deps.Hosts, profiles: deps.Profiles, relationships: deps.Hosts, targetPolicy: deps.TargetPolicy, agentTrust: deps.AgentTrust},
		AccessProfileService: &AccessProfileService{profiles: deps.Profiles, secretReader: deps.Secrets},
		JoinTokenService: &JoinTokenService{joinCheck: deps.JoinChecker, identities: deps.Identities, tokens: deps.JoinTokens, profiles: deps.Profiles, secretReader: deps.Secrets,
			joinHosts: deps.Hosts, inOneStep: deps.InOneStep, joinPolicy: deps.TargetPolicy, throttle: deps.JoinThrottle, throttlePolicy: deps.JoinThrottlePolicy},
		HostGroupService:         &HostGroupService{store: deps.Hosts},
		HostPrepareService:       &HostPrepareService{configurations: deps.Hosts, operations: deps.Operations},
		OperationService:         &OperationService{operations: deps.Operations},
		ScheduleService:          &ScheduleService{identities: deps.Identities, schedules: deps.Operations},
		ConfigurationService:     &ConfigurationService{configurations: deps.Hosts, secretReader: deps.Secrets},
		ConfigAssignmentService:  &ConfigAssignmentService{profiles: deps.Profiles, catalogs: deps.Hosts, configurations: deps.Hosts, enforcements: deps.Hosts, hosts: deps.Hosts, reconciliations: deps.Hosts, standing: deps.Hosts},
		ConfigPlanService:        &ConfigPlanService{configPolicies: deps.Hosts, configurations: deps.Hosts, hosts: deps.Hosts, relationships: deps.Hosts},
		ConfigApplyService:       &ConfigApplyService{configurations: deps.Hosts, operations: deps.Operations, rollouts: deps.Hosts, workflowRuns: deps.Operations},
		ConfigRolloutService:     &ConfigRolloutService{configurations: deps.Hosts, hosts: deps.Hosts, identities: deps.Identities, operations: deps.Operations, rollouts: deps.Hosts},
		ConfigDriftService:       &ConfigDriftService{catalogs: deps.Hosts, configurations: deps.Hosts, enforcements: deps.Hosts, findings: deps.Hosts, hosts: deps.Hosts, identities: deps.Identities, reconciliations: deps.Hosts},
		ConfigEnforcementService: &ConfigEnforcementService{configurations: deps.Hosts, enforcements: deps.Hosts, environments: deps.Environments, hosts: deps.Hosts, identities: deps.Identities, pauses: deps.Hosts, reconciliations: deps.Hosts, standing: deps.Hosts},
		ConfigCatalogService:     &ConfigCatalogService{agentBindings: deps.AgentBindings, catalogSigner: deps.CatalogSigner, catalogs: deps.Hosts, configurations: deps.Hosts, enforcements: deps.Hosts, identities: deps.Identities, standing: deps.Hosts},
		ConfigPolicyService:      &ConfigPolicyService{configPolicies: deps.Hosts, configurations: deps.Hosts},
		ConfigReportService:      &ConfigReportService{members: asMemberDirectory(deps.MemberRoles), auditTrail: deps.AuditTrail, configurations: deps.Hosts, hostFacts: deps.Hosts, hosts: deps.Hosts, operations: deps.Operations, reconciliations: deps.Hosts},
		WorkflowService:          &WorkflowService{workflows: deps.Operations},
		RunTemplateService:       &RunTemplateService{templates: deps.Operations},
		WorkflowRunService:       &WorkflowRunService{hosts: deps.Hosts, identities: deps.Identities, workflowRuns: deps.Operations, workflows: deps.Operations},
		WorkflowStepService:      &WorkflowStepService{configurations: deps.Hosts, identities: deps.Identities, operations: deps.Operations, pauses: deps.Hosts, workflowRuns: deps.Operations, workflows: deps.Operations},
	}
	s.ImportService = &ImportService{inOneStep: deps.InOneStep, environments: deps.EnvironmentStore, host: s.HostService, targets: s.targetResolver,
		scope: s.inventoryScope, reader: s.configReader, secrets: s.ConfigurationService, assignments: s.ConfigAssignmentService,
		templates: deps.Operations, schedules: deps.Operations, imports: deps.Operations, executors: deps.Hosts, allowLists: deps.Hosts, workflows: deps.Operations, hostKeyPolicy: deps.HostKeyPolicy}
	s.operationBuilder.rules = s.runRules
	s.OperationService.approvers = s.approverRule
	s.ConfigRolloutService.approvers = s.approverRule
	s.WorkflowRunService.approvers = s.approverRule
	s.ConfigEnforcementService.approvers = s.approverRule
	s.operationBuilder.scope = s.inventoryScope
	s.operationBuilder.approvers = s.approverRule
	s.OperationService.scope = s.inventoryScope
	s.policyGate.reader = s.configReader
	s.configReader.scope = s.inventoryScope
	s.HostService.targets = s.targetResolver
	s.HostService.scope = s.inventoryScope
	s.JoinTokenService.scope = s.inventoryScope
	s.JoinTokenService.targets = s.targetResolver
	s.JoinTokenService.assignments, s.timetables = deps.Hosts, deps.Operations
	s.HostGroupService.targets = s.targetResolver
	s.HostPrepareService.rules = s.runRules
	s.HostPrepareService.approvers = s.approverRule
	s.HostPrepareService.targets = s.targetResolver
	s.HostPrepareService.builder = s.operationBuilder
	s.HostPrepareService.reader = s.configReader
	s.OperationService.targets = s.targetResolver
	s.OperationService.builder = s.operationBuilder
	s.OperationService.applyService = s.ConfigApplyService
	s.OperationService.actors = s.actorDirectory
	s.ScheduleService.rules = s.runRules
	s.ScheduleService.targets = s.targetResolver
	s.ScheduleService.builder = s.operationBuilder
	s.ScheduleService.actors = s.actorDirectory
	s.ConfigurationService.reader = s.configReader
	s.ConfigAssignmentService.targets = s.targetResolver
	s.ConfigAssignmentService.scope = s.inventoryScope
	s.ConfigAssignmentService.reader = s.configReader
	s.ConfigAssignmentService.actors = s.actorDirectory
	s.configurationService = s.ConfigurationService
	s.ConfigAssignmentService.planService = s.ConfigPlanService
	s.ConfigAssignmentService.enforcementService = s.ConfigEnforcementService
	s.ConfigPlanService.rules = s.runRules
	s.ConfigPlanService.targets = s.targetResolver
	s.ConfigPlanService.builder = s.operationBuilder
	s.ConfigPlanService.reader = s.configReader
	s.ConfigApplyService.rules = s.runRules
	s.ConfigApplyService.actors = s.actorDirectory
	s.ConfigApplyService.targets = s.targetResolver
	s.ConfigApplyService.builder = s.operationBuilder
	s.ConfigApplyService.reader = s.configReader
	s.ConfigApplyService.gate = s.policyGate
	s.ConfigApplyService.planService = s.ConfigPlanService
	s.ConfigRolloutService.rules = s.runRules
	s.ConfigRolloutService.targets = s.targetResolver
	s.ConfigRolloutService.scope = s.inventoryScope
	s.ConfigRolloutService.builder = s.operationBuilder
	s.ConfigRolloutService.actors = s.actorDirectory
	s.ConfigRolloutService.reader = s.configReader
	s.ConfigRolloutService.gate = s.policyGate
	s.ConfigRolloutService.planService = s.ConfigPlanService
	s.ConfigRolloutService.applyService = s.ConfigApplyService
	s.ConfigDriftService.targets = s.targetResolver
	s.ConfigDriftService.actors = s.actorDirectory
	s.ConfigDriftService.reader = s.configReader
	s.ConfigDriftService.planService = s.ConfigPlanService
	s.ConfigDriftService.enforcementService = s.ConfigEnforcementService
	s.ConfigEnforcementService.rules = s.runRules
	s.ConfigEnforcementService.targets = s.targetResolver
	s.ConfigEnforcementService.actors = s.actorDirectory
	s.ConfigEnforcementService.reader = s.configReader
	s.ConfigEnforcementService.gate = s.policyGate
	s.assignmentService = s.ConfigAssignmentService
	s.ConfigEnforcementService.applyService = s.ConfigApplyService
	s.ConfigCatalogService.targets = s.targetResolver
	s.ConfigCatalogService.actors = s.actorDirectory
	s.ConfigCatalogService.reader = s.configReader
	s.ConfigCatalogService.gate = s.policyGate
	s.ConfigCatalogService.planService = s.ConfigPlanService
	s.ConfigCatalogService.enforcementService = s.ConfigEnforcementService
	s.ConfigPolicyService.targets = s.targetResolver
	s.ConfigPolicyService.scope = s.inventoryScope
	s.ConfigPolicyService.reader = s.configReader
	s.ConfigReportService.targets = s.targetResolver
	s.ConfigReportService.reader = s.configReader
	s.driftService = s.ConfigDriftService
	s.WorkflowService.rules = s.runRules
	s.WorkflowRunService.rules = s.runRules
	s.WorkflowRunService.targets = s.targetResolver
	s.WorkflowRunService.scope = s.inventoryScope
	s.WorkflowRunService.builder = s.operationBuilder
	s.WorkflowRunService.gate = s.policyGate
	s.WorkflowRunService.workflowService = s.WorkflowService
	s.stepService = s.WorkflowStepService
	s.WorkflowStepService.rules = s.runRules
	s.WorkflowStepService.targets = s.targetResolver
	s.WorkflowStepService.builder = s.operationBuilder
	s.WorkflowStepService.actors = s.actorDirectory
	s.WorkflowStepService.reader = s.configReader
	s.WorkflowStepService.gate = s.policyGate
	s.WorkflowStepService.planService = s.ConfigPlanService
	s.WorkflowStepService.applyService = s.ConfigApplyService
	s.WorkflowStepService.workflowService = s.WorkflowService
	s.runService = s.WorkflowRunService
	return s
}
