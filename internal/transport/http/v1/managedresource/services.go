package managedresource

import (
	"context"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// The handlers see each service only through what they call on it.

type hostService interface {
	CheckHost(ctx context.Context, principal domain.Principal, id resource.ID) (*service.HostCheck, error)
	CreateHostInEnvironment(ctx context.Context, principal domain.Principal, environmentID int, name string, labels map[string]string, spec resource.HostSpec) (*resource.Host, error)
	CreateHostRelationship(ctx context.Context, principal domain.Principal, from, to service.HostRelationshipEndSpec) (*resource.HostRelationship, error)
	CreateHostsBatch(ctx context.Context, principal domain.Principal, hosts []service.HostCreate, validateOnly bool) (*service.BatchHostsResult, error)
	DeleteHost(ctx context.Context, principal domain.Principal, id resource.ID, revision uint64) error
	DeleteHostRelationship(ctx context.Context, principal domain.Principal, id resource.ID) error
	GetHostDetail(ctx context.Context, principal domain.Principal, id resource.ID) (*service.HostDetail, error)
	GetHostFactsHistory(ctx context.Context, principal domain.Principal, id resource.ID) (*service.HostFactsHistory, error)
	GetHostPackages(ctx context.Context, principal domain.Principal, id resource.ID) (*service.HostPackages, error)
	ListHostRelationships(ctx context.Context, principal domain.Principal, hostRef string, after resource.ID, limit int) (*resource.Page[resource.HostRelationship], error)
	ListHosts(ctx context.Context, principal domain.Principal, query service.HostQuery) (*resource.Page[resource.Host], error)
	PreviewTargets(ctx context.Context, principal domain.Principal, rule domain.TargetRule) (*resource.HostTargetSet, error)
	PreviewRun(ctx context.Context, principal domain.Principal, rule domain.TargetRule, task string) (*resource.HostTargetSet, error)
	SetHostLabels(ctx context.Context, principal domain.Principal, id resource.ID, revision uint64, labels map[string]string) (*resource.Host, error)
	TrustAgentIdentity(ctx context.Context, principal domain.Principal, id resource.ID, agentID, address string, expectedRevision uint64) (*resource.Host, error)
	TrustHostKeys(ctx context.Context, principal domain.Principal, id resource.ID, expectedGeneration uint64,
		fingerprints []string, replace bool) (*resource.Host, error)
	UpdateHostInEnvironment(ctx context.Context, principal domain.Principal, id resource.ID, revision, generation uint64, environmentID int, spec resource.HostSpec) error
}

type accessProfileService interface {
	CreateAccessProfile(ctx context.Context, principal domain.Principal, name, description string, spec resource.AccessProfileSpec) (*resource.AccessProfile, error)
	CreateAccessProfileWithKey(ctx context.Context, principal domain.Principal, name, description string, spec resource.AccessProfileSpec) (*service.AccessProfileCreated, error)
	GenerateAccessProfileKey(ctx context.Context, principal domain.Principal, id resource.ID, expectedRevision uint64) (*service.GeneratedProfileKey, error)
	DeleteAccessProfile(ctx context.Context, principal domain.Principal, id resource.ID) error
	GetAccessProfile(ctx context.Context, principal domain.Principal, id resource.ID) (*service.AccessProfileView, error)
	ListAccessProfiles(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.AccessProfile], error)
	RotateAccessProfileCredential(ctx context.Context, principal domain.Principal, id resource.ID, expected, secretVersion uint64) (*resource.AccessProfileRevision, error)
	UpdateAccessProfile(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64, spec resource.AccessProfileSpec) (*resource.AccessProfileRevision, error)
}

type importService interface {
	Import(ctx context.Context, principal domain.Principal, request service.ImportRequest) (*service.ImportResult, error)
	GetImport(ctx context.Context, principal domain.Principal, ref string) (*service.ImportDetail, error)
	GetImportNumber(ctx context.Context, principal domain.Principal, ref string, number uint64) (*service.ImportNumberDetail, error)
	Rollback(ctx context.Context, principal domain.Principal, ref string, number uint64, request service.ImportRequest) (*service.ImportResult, error)
	Remove(ctx context.Context, principal domain.Principal, ref string, request service.ImportRemovalRequest) (*service.ImportRemoval, error)
	Export(ctx context.Context, principal domain.Principal, name string, folder bool) (*service.ImportExport, error)
	ListImportNumbers(ctx context.Context, principal domain.Principal, ref string, before uint64, limit int) (*resource.Page[resource.ImportNumber], error)
	ListImports(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Import], error)
	ImportsOf(ctx context.Context, principal domain.Principal, kind string, ids []string) (*resource.Page[service.ImportOfThings], error)
}

type hostGroupService interface {
	CreateHostGroup(ctx context.Context, principal domain.Principal, name string, spec resource.HostGroupSpec) (*resource.HostGroup, error)
	DeleteHostGroup(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) error
	GetHostGroup(ctx context.Context, principal domain.Principal, ref string) (*resource.HostGroup, error)
	ListHostGroups(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.HostGroup], error)
	UpdateHostGroup(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64, spec resource.HostGroupSpec) (*resource.HostGroup, error)
}

type hostPrepareService interface {
	IssueHostPermissions(ctx context.Context, principal domain.Principal, request service.HostPermissionRequest, validateOnly bool) (*service.HostPermissions, error)
	PrepareHosts(ctx context.Context, principal domain.Principal, request service.HostPrepareRequest, validateOnly bool) (*service.HostPreparation, error)
}

type operationService interface {
	ApproveOperation(ctx context.Context, principal domain.Principal, id resource.ID, roleMissingIn ...string) (*resource.Operation, error)
	CancelOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Operation, error)
	ExportOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.OperationExport, error)
	FollowOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*service.FollowedOperation, error)
	ForecastRun(ctx context.Context, principal domain.Principal, hosts []resource.Host, run service.RunPreview) (*resource.RunForecast, error)
	GetOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Operation, error)
	ListOperations(ctx context.Context, principal domain.Principal, filter resource.OperationListFilter) (*resource.Page[resource.OperationSummary], error)
	RejectOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Operation, error)
	SubmitFromTemplate(ctx context.Context, principal domain.Principal, request service.TemplateRunRequest) (*resource.Operation, error)
	SubmitIdempotent(ctx context.Context, principal domain.Principal, key string, request service.SubmitRequest, submit func(context.Context) (*resource.Operation, error)) (*resource.Operation, error)
	SubmitOperation(ctx context.Context, principal domain.Principal, hostIDs []resource.ID, request service.TaskRequest) (*resource.Operation, error)
	SubmitOperationForRule(ctx context.Context, principal domain.Principal, rule domain.TargetRule,
		expectTargetsHash string, request service.TaskRequest) (*resource.Operation, error)
	TargetOutput(ctx context.Context, principal domain.Principal, id, hostID resource.ID, stream resource.OutputStream, from int64) (*resource.TargetOutput, error)
}

// submissionGate is the first check of a submission.
type submissionGate interface {
	MaySubmit(principal domain.Principal, request service.TaskRequest, template bool) error
}

type scheduleService interface {
	CreateSchedule(ctx context.Context, principal domain.Principal, name string, spec resource.ScheduleSpec,
		expectTargetsHash string) (*resource.Schedule, error)
	DeleteSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) error
	DisableSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) (*resource.Schedule, error)
	EnableSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64,
		confirmEnvironment []string) (*resource.Schedule, error)
	GetSchedule(ctx context.Context, principal domain.Principal, ref string) (*resource.Schedule, error)
	ListSchedules(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Schedule], error)
	UpdateSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64,
		spec resource.ScheduleSpec, expectTargetsHash string) (*resource.Schedule, error)
}

type configurationService interface {
	DocumentWithFiles(principal domain.Principal, document importfile.File, files []importfile.File) ([]byte, error)
	CreateConfiguration(ctx context.Context, principal domain.Principal, name string, document []byte,
		source *resource.ConfigSource, review *resource.ConfigReview) (*resource.Configuration, error)
	DeleteConfiguration(ctx context.Context, principal domain.Principal, id resource.ID, latest uint64) error
	GetConfiguration(ctx context.Context, principal domain.Principal, ref string) (*resource.Configuration, error)
	GetConfigurationRevision(ctx context.Context, principal domain.Principal, ref string, number uint64) (*resource.ConfigurationRevision, error)
	GetConfigurationRevisionByDigest(ctx context.Context, principal domain.Principal, ref, digest string) (*resource.ConfigurationRevision, error)
	ListCompliancePacks(_ context.Context, principal domain.Principal) ([]resource.CompliancePack, error)
	ListConfigurationRevisions(ctx context.Context, principal domain.Principal, ref string,
		after uint64, limit int) (*resource.Page[resource.ConfigurationRevision], error)
	ValidateConfiguration(ctx context.Context, principal domain.Principal, document []byte) (*service.ConfigurationCheck, error)
	ListConfigurations(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Configuration], error)
	PublishConfigurationRevision(ctx context.Context, principal domain.Principal, id resource.ID,
		expected uint64, document []byte, source *resource.ConfigSource, review *resource.ConfigReview, ifChanged bool) (*resource.ConfigurationRevision, error)
}

type configAssignmentService interface {
	CreateConfigAssignment(ctx context.Context, principal domain.Principal, name string,
		spec resource.ConfigAssignmentSpec, expectTargetsHash string) (*resource.ConfigAssignment, error)
	DeleteConfigAssignment(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) error
	GetConfigAllowList(ctx context.Context, principal domain.Principal, ref string) (*service.ConfigAllowListView, error)
	GetConfigAssignment(ctx context.Context, principal domain.Principal, ref string) (*resource.ConfigAssignment, error)
	ListConfigAssignments(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.ConfigAssignment], error)
	PromoteConfigAssignment(ctx context.Context, principal domain.Principal, id resource.ID,
		from string, request service.ConfigMoveRequest) (*service.ConfigMove, error)
	RollbackConfigAssignment(ctx context.Context, principal domain.Principal, id resource.ID,
		number uint64, digest string, request service.ConfigMoveRequest) (*service.ConfigMove, error)
	UpdateConfigAssignment(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64,
		spec resource.ConfigAssignmentSpec, expectTargetsHash string) (*resource.ConfigAssignment, error)
}

type configPlanService interface {
	ListConfigPlans(ctx context.Context, principal domain.Principal, filter resource.ConfigPlanListFilter) (*resource.Page[resource.ConfigPlanSummary], error)
	GetConfigPlan(ctx context.Context, principal domain.Principal, id resource.ID) (*service.ConfigPlanView, error)
	PlanConfigAssignment(ctx context.Context, principal domain.Principal, ref string) (*service.ConfigPlanView, error)
}

type configApplyService interface {
	ApplyConfigPlan(ctx context.Context, principal domain.Principal, planID resource.ID, hash string) (*service.ConfigApplyView, error)
	GetConfigApply(ctx context.Context, principal domain.Principal, planID resource.ID) (*service.ConfigApplyView, error)
}

type configRolloutService interface {
	ListConfigRollouts(ctx context.Context, principal domain.Principal, filter resource.ConfigRolloutListFilter) (*resource.Page[resource.ConfigRolloutSummary], error)
	AbortConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID) (*service.ConfigRolloutView, error)
	ApproveConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID, stage int) (*service.ConfigRolloutView, error)
	GetConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID) (*service.ConfigRolloutView, error)
	PauseConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID) (*service.ConfigRolloutView, error)
	RejectConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID, stage int) (*service.ConfigRolloutView, error)
	ResumeConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID) (*service.ConfigRolloutView, error)
	StartConfigRollout(ctx context.Context, principal domain.Principal, planID resource.ID, hash string,
		settings resource.ConfigRolloutSettings) (*service.ConfigApplyView, error)
}

type configDriftService interface {
	GetConfigAssignmentDrift(ctx context.Context, principal domain.Principal, ref string) (*service.ConfigDriftView, error)
	GetHostDrift(ctx context.Context, principal domain.Principal, hostID resource.ID) (*service.HostDrift, error)
}

type configEnforcementService interface {
	ApproveConfigEnforcement(ctx context.Context, principal domain.Principal, ref string, expected uint64) (*resource.ConfigAssignment, error)
	ListConfigEnforcementPauses(ctx context.Context, principal domain.Principal, ref string) ([]resource.ConfigEnforcementPause, error)
	PauseConfigEnforcement(ctx context.Context, principal domain.Principal, ref, kind string, hostID resource.ID,
		start, end time.Time, reason string) (*resource.ConfigEnforcementPause, error)
	ResumeConfigEnforcement(ctx context.Context, principal domain.Principal, ref, pauseRef string) error
}

type configPolicyService interface {
	CreateConfigPolicy(ctx context.Context, principal domain.Principal, name string, document []byte) (*resource.ConfigPolicy, error)
	DeleteConfigPolicy(ctx context.Context, principal domain.Principal, id resource.ID, latest uint64) error
	GetConfigPolicy(ctx context.Context, principal domain.Principal, ref string) (*resource.ConfigPolicy, error)
	GetConfigPolicyRevision(ctx context.Context, principal domain.Principal, ref string, number uint64) (*resource.ConfigPolicyRevision, error)
	ListConfigPolicies(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.ConfigPolicy], error)
	ListConfigPolicyDecisions(ctx context.Context, principal domain.Principal, ref string) ([]resource.ConfigPolicyDecision, error)
	ListConfigPolicyRevisions(ctx context.Context, principal domain.Principal, ref string,
		after uint64, limit int) (*resource.Page[resource.ConfigPolicyRevision], error)
	PublishConfigPolicyRevision(ctx context.Context, principal domain.Principal, id resource.ID,
		expected uint64, document []byte) (*resource.ConfigPolicyRevision, error)
	TestConfigPolicy(ctx context.Context, principal domain.Principal, document []byte) (*service.ConfigPolicyTestResult, error)
}

type configReportService interface {
	ExplainConfigItem(ctx context.Context, principal domain.Principal, ref, itemID string) (*service.Explanation, error)
	ExplainHost(ctx context.Context, principal domain.Principal, hostID resource.ID) (*service.Explanation, error)
	GetComplianceReport(ctx context.Context, principal domain.Principal, query service.ComplianceQuery) (*service.ComplianceReport, error)
	GetConfigPlanProvenance(ctx context.Context, principal domain.Principal, planID resource.ID) (*service.ConfigProvenance, error)
	GetOperationProvenance(ctx context.Context, principal domain.Principal, operationID resource.ID) (*service.ConfigProvenance, error)
	ListFiles(context.Context, domain.Principal, service.FileQuery) ([]service.FileEntry, string, error)
	ShowFile(context.Context, domain.Principal, string) (*service.File, error)
}

type runTemplateService interface {
	CreateRunTemplate(ctx context.Context, principal domain.Principal, name string, spec resource.RunTemplateSpec) (*resource.RunTemplate, error)
	DeleteRunTemplate(ctx context.Context, principal domain.Principal, ref string) error
	GetRunTemplate(ctx context.Context, principal domain.Principal, ref string) (*resource.RunTemplate, error)
	GetRunTemplateRevision(ctx context.Context, principal domain.Principal, ref string, number uint64) (*resource.RunTemplateRevision, error)
	ListRunTemplates(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.RunTemplate], error)
	ValidateRunTemplate(ctx context.Context, principal domain.Principal, spec resource.RunTemplateSpec) (*service.RunTemplateCheck, error)
	PublishRunTemplateRevision(ctx context.Context, principal domain.Principal, ref string,
		expected uint64, spec resource.RunTemplateSpec) (*resource.RunTemplateRevision, error)
}

type workflowService interface {
	CreateWorkflow(ctx context.Context, principal domain.Principal, name string, document []byte) (*resource.Workflow, error)
	GetWorkflow(ctx context.Context, principal domain.Principal, ref string) (*resource.Workflow, error)
	GetWorkflowVersion(ctx context.Context, principal domain.Principal, ref string, number uint64) (*resource.WorkflowVersion, error)
	ListWorkflowVersions(ctx context.Context, principal domain.Principal, ref string,
		after uint64, limit int) (*resource.Page[resource.WorkflowVersion], error)
	ListWorkflows(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Workflow], error)
	PublishWorkflowVersion(ctx context.Context, principal domain.Principal, id resource.ID,
		expected uint64, document []byte) (*resource.WorkflowVersion, error)
}

type workflowRunService interface {
	AbortWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.WorkflowRun, error)
	ApproveWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID, stepID string) (*resource.WorkflowRun, error)
	GetWorkflowRunStatus(ctx context.Context, principal domain.Principal, id resource.ID) (*service.WorkflowRunView, error)
	ListWorkflowRuns(ctx context.Context, principal domain.Principal, ref string,
		after resource.ID, limit int) (*resource.Page[resource.WorkflowRunSummary], error)
	PauseWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.WorkflowRun, error)
	RejectWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID, stepID string) (*resource.WorkflowRun, error)
	ResumeWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.WorkflowRun, error)
	StartWorkflowRun(ctx context.Context, principal domain.Principal, ref string,
		settings resource.WorkflowRunSettings) (*resource.WorkflowRun, error)
	StartWorkflowRunIdempotent(ctx context.Context, principal domain.Principal, key, ref string,
		settings resource.WorkflowRunSettings) (*resource.WorkflowRun, error)
}

type Handler struct {
	hosts          hostService
	profiles       accessProfileService
	groups         hostGroupService
	preparations   hostPrepareService
	operations     operationService
	submissions    submissionGate
	schedules      scheduleService
	configurations configurationService
	assignments    configAssignmentService
	plans          configPlanService
	applies        configApplyService
	rollouts       configRolloutService
	drift          configDriftService
	enforcement    configEnforcementService
	policies       configPolicyService
	reports        configReportService
	workflows      workflowService
	runTemplates   runTemplateService
	runs           workflowRunService
	imports        importService
	streamState
	policyTests userLimit
}

func NewHandler(application *service.ManagedResourceService) *Handler {
	return &Handler{
		hosts:          application.HostService,
		profiles:       application.AccessProfileService,
		groups:         application.HostGroupService,
		preparations:   application.HostPrepareService,
		operations:     application.OperationService,
		submissions:    application,
		schedules:      application.ScheduleService,
		configurations: application.ConfigurationService,
		assignments:    application.ConfigAssignmentService,
		plans:          application.ConfigPlanService,
		applies:        application.ConfigApplyService,
		rollouts:       application.ConfigRolloutService,
		drift:          application.ConfigDriftService,
		enforcement:    application.ConfigEnforcementService,
		policies:       application.ConfigPolicyService,
		reports:        application.ConfigReportService,
		workflows:      application.WorkflowService,
		runTemplates:   application.RunTemplateService,
		runs:           application.WorkflowRunService,
		imports:        application.ImportService,
	}
}
