package service

import (
	"context"
	"crypto"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

var ErrAccessProfileOwnerRequired = errors.New("workspace owner permission is required for Access Profile management")

type factsStore interface {
	resource.HostFactsRepository
	resource.HostFactsHistoryRepository
}

type scheduleStore interface {
	resource.ScheduleRepository
	resource.ScheduleFiringRepository
}

type SecretReferenceReader interface {
	Describe(context.Context, domain.Principal, string) (secrets.Metadata, error)
	Versions(context.Context, domain.Principal, string) ([]secrets.Version, error)
}

// ManagedResourceDeps is what a ManagedResourceService is built from. Nothing
// can be added or replaced after construction.
type ManagedResourceDeps struct {
	// Required.
	Hosts           resource.HostStore
	Profiles        resource.AccessProfileRepository
	Operations      resource.ApplicationOperationStore
	ExecutionPolicy func() domain.ExecutionPolicy

	// Every server process sets these; without one the calls that need it are
	// refused, except as noted.
	Secrets SecretReferenceReader
	// Environments enables the "environment" selector field.
	Environments EnvironmentNames
	// TargetPolicy makes host registration and update refuse an endpoint the
	// SSH target policy denies. Without it only dialing enforces the policy.
	TargetPolicy func() netpolicy.Policy
	// RunApproval is which runs wait for a second owner's approval (ADR-066).
	// The zero policy requires none.
	RunApproval domain.RunApprovalPolicy
	// Identities rebuilds who a schedule, rollout, workflow run or enforce
	// apply acts for.
	Identities ScheduleIdentities
	// MemberRoles gives a stored member's environment roles (ADR-111 §6); nil
	// means none, so stored work is judged by the workspace role alone.
	MemberRoles domain.MemberEnvironmentRoleStore
	// AgentBindings lets acceptance cover which agent serves a Host.
	AgentBindings AgentBindings

	// Optional by role.

	// HostChecker enables CheckHost (API).
	HostChecker HostChecker
	// AuditTrail lets explanations list audit events, to callers who may read
	// the audit trail (API).
	AuditTrail domain.AuditStore
	// CatalogSigner lets the service issue agent-local convergence catalogs,
	// signed with the controller's signing key (drift checker).
	CatalogSigner crypto.Signer
}

func NewManagedResourceService(deps ManagedResourceDeps) (*ManagedResourceService, error) {
	if deps.Hosts == nil || deps.Profiles == nil || deps.Operations == nil || deps.ExecutionPolicy == nil {
		return nil, errors.New("managed resource service requires repositories and execution policy")
	}
	return compose(deps), nil
}

// withApprovalTTL gives a held run an hour to be approved unless the policy
// says otherwise.
func withApprovalTTL(policy domain.RunApprovalPolicy) domain.RunApprovalPolicy {
	if policy.TTL <= 0 {
		policy.TTL = time.Hour
	}
	return policy
}

// errTargetDenied is fixed so a refusal does not describe the policy's rules.
var errTargetDenied = fmt.Errorf("%w: %w (check the address and port)", domain.ErrInvalidInput, domain.ErrTargetNotAllowed)

// checkTarget refuses a denied endpoint before it is stored. Hostnames are not
// resolved here. Agent hosts are never dialed, so their endpoint is not checked.
// A profile that cannot be read does not exempt the endpoint.
func (s *HostService) checkTarget(ctx context.Context, workspaceID domain.WorkspaceID, spec resource.HostSpec) error {
	if s.targetPolicy == nil || s.targetPolicy().CheckEndpoint(spec.AccessTarget.Endpoint) == nil {
		return nil
	}
	if spec.AccessProfileID != "" {
		profile, err := s.profiles.GetAccessProfile(ctx, workspaceID, spec.AccessProfileID)
		if err == nil {
			revision, err := s.profiles.GetAccessProfileRevision(ctx, workspaceID, profile.ID, profile.CurrentRevision)
			if err == nil && revision.Spec.Connector == resource.ConnectorAgent {
				return nil
			}
		}
	}
	return errTargetDenied
}

// CreateHost creates a host in the workspace's default environment.
func (s *HostService) CreateHost(ctx context.Context, principal domain.Principal, name string, labels map[string]string, spec resource.HostSpec) (*resource.Host, error) {
	return s.CreateHostInEnvironment(ctx, principal, 0, name, labels, spec)
}

// resolveEnvironment returns the environment a host should be in. 0 means the
// workspace's default environment; any other ID must exist in the workspace.
// Without an environment source (tests) 0 stays 0.
func (s *inventoryScope) resolveEnvironment(ctx context.Context, workspaceID domain.WorkspaceID, requested int) (int, error) {
	if requested < 0 {
		return 0, domain.ErrEnvironmentUnknown
	}
	if s.environments == nil {
		if requested != 0 {
			return 0, domain.ErrEnvironmentUnknown
		}
		return 0, nil
	}
	list, err := s.environments.ListEnvironments(ctx, workspaceID)
	if err != nil {
		return 0, err
	}
	for _, environment := range list {
		if requested > 0 && environment.ID == requested {
			return requested, nil
		}
		if requested == 0 && strings.EqualFold(environment.Name, domain.DefaultEnvironmentName) {
			return environment.ID, nil
		}
	}
	if requested == 0 {
		return 0, nil // no default yet (database has no default environment)
	}
	return 0, domain.ErrEnvironmentUnknown
}

// CreateHostInEnvironment creates a host in environmentID (0 = default).
func (s *HostService) CreateHostInEnvironment(ctx context.Context, principal domain.Principal, environmentID int, name string, labels map[string]string, spec resource.HostSpec) (*resource.Host, error) {
	if err := authorizeHostWrite(principal); err != nil {
		return nil, err
	}
	// Binding a host to an Access Profile decides where an owner-provisioned
	// credential is sent, so it needs the same authority as the profile itself.
	if spec.AccessProfileID != "" {
		if err := authorizeProfileOwner(principal); err != nil {
			return nil, err
		}
	}
	environmentID, err := s.scope.resolveEnvironment(ctx, principal.WorkspaceID, environmentID)
	if err != nil {
		return nil, err
	}
	if err = s.scope.requireIn(ctx, principal, domain.PermissionInventoryWrite, environmentID); err != nil {
		return nil, err
	}
	host, err := resource.NewHost(principal.WorkspaceID, environmentID, name, labels, spec, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err = s.checkTarget(ctx, principal.WorkspaceID, host.Spec); err != nil {
		return nil, err
	}
	if err = s.hosts.CreateHost(ctx, host); err != nil {
		return nil, err
	}
	return host, nil
}

func (s *HostService) UpdateHost(ctx context.Context, principal domain.Principal, id resource.ID, revision, generation uint64, spec resource.HostSpec) error {
	return s.UpdateHostInEnvironment(ctx, principal, id, revision, generation, 0, spec)
}

// UpdateHostInEnvironment replaces a host's spec and, when environmentID is
// not 0, moves it to that environment (0 = leave it where it is). A move
// needs only inventory write, like a label change: it never changes where a
// credential is presented. The two writes are separate revisions, so a failure
// between them leaves the host moved with its old spec; the caller sees the
// error and retries against the new revision.
func (s *HostService) UpdateHostInEnvironment(ctx context.Context, principal domain.Principal, id resource.ID, revision, generation uint64, environmentID int, spec resource.HostSpec) error {
	if err := authorizeHostWrite(principal); err != nil {
		return err
	}
	target := 0
	if environmentID != 0 {
		var err error
		if target, err = s.scope.resolveEnvironment(ctx, principal.WorkspaceID, environmentID); err != nil {
			return err
		}
	}
	// A move needs the role in both environments (ADR-111 §4).
	var moveTo []int
	if target != 0 {
		moveTo = append(moveTo, target)
	}
	if err := s.scope.requireHostIn(ctx, principal, domain.PermissionInventoryWrite, id, moveTo...); err != nil {
		return err
	}
	if err := s.scope.guardHost(ctx, principal.WorkspaceID, id, target); err != nil {
		return err
	}
	// Before any write, so a refused update does not move the host either.
	if err := s.checkTarget(ctx, principal.WorkspaceID, spec); err != nil {
		return err
	}
	if spec.AccessProfileID == "" && target == 0 {
		return s.hosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{
			WorkspaceID:        principal.WorkspaceID,
			ID:                 id,
			ExpectedRevision:   revision,
			ExpectedGeneration: generation,
			Spec:               spec,
			Now:                time.Now().UTC(),
		})
	}
	current, err := s.hosts.GetHost(ctx, principal.WorkspaceID, id)
	if err != nil {
		return err
	}
	if current.Metadata.Revision != revision {
		return resource.ErrConflict // the store would reject it too; never authorize against a stale spec
	}
	if spec.AccessProfileID != "" {
		if credentialBindingChanged(current.Spec, spec) {
			if err = authorizeProfileOwner(principal); err != nil {
				return err
			}
		}
		// Keys trusted for one endpoint say nothing about another: a moved
		// Host is scanned again under its profile's host-key policy. Trust the
		// caller changed explicitly together with the endpoint is kept.
		if current.Spec.AccessTarget.Endpoint != spec.AccessTarget.Endpoint &&
			slices.Equal(current.Spec.AccessTarget.Trust, spec.AccessTarget.Trust) {
			spec.AccessTarget.Trust = nil
		}
	}
	if target != 0 && current.Metadata.EnvironmentID != target {
		if err = s.hosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{
			WorkspaceID:      principal.WorkspaceID,
			ID:               id,
			ExpectedRevision: revision,
			Name:             current.Metadata.Name,
			EnvironmentID:    target,
			Labels:           current.Metadata.Labels,
			Now:              time.Now().UTC(),
		}); err != nil {
			return err
		}
		revision++
	}
	return s.hosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{
		WorkspaceID:        principal.WorkspaceID,
		ID:                 id,
		ExpectedRevision:   revision,
		ExpectedGeneration: generation,
		Spec:               spec,
		Now:                time.Now().UTC(),
	})
}

// credentialBindingChanged reports whether next changes where the bound
// profile's credential would be presented: the profile or its pinned
// revision, the endpoint, or the trusted host keys. An operator who could
// change these could point an owner's SSH credential at a server they control
// and capture it (AUDIT S-02).
func credentialBindingChanged(current, next resource.HostSpec) bool {
	if current.AccessProfileID != next.AccessProfileID || current.ProfileRevision != next.ProfileRevision ||
		current.AccessTarget.Endpoint != next.AccessTarget.Endpoint || len(current.AccessTarget.Trust) != len(next.AccessTarget.Trust) {
		return true
	}
	for i := range current.AccessTarget.Trust {
		if current.AccessTarget.Trust[i] != next.AccessTarget.Trust[i] {
			return true
		}
	}
	return false
}

func (s *AccessProfileService) CreateAccessProfile(ctx context.Context, principal domain.Principal, name, description string, spec resource.AccessProfileSpec) (*resource.AccessProfile, error) {
	if err := authorizeProfileOwner(principal); err != nil {
		return nil, err
	}
	if err := s.validateSecretReference(ctx, principal, spec); err != nil {
		return nil, err
	}
	if _, err := resource.ParseHostCertificateAuthorities(spec.HostCertificateAuthorities); err != nil {
		return nil, err
	}
	profile, revision, err := resource.NewAccessProfile(principal.WorkspaceID, name, description, spec, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err = s.profiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		return nil, err
	}
	return profile, nil
}

func (s *AccessProfileService) UpdateAccessProfile(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64, spec resource.AccessProfileSpec) (*resource.AccessProfileRevision, error) {
	if err := authorizeProfileOwner(principal); err != nil {
		return nil, err
	}
	if err := s.validateSecretReference(ctx, principal, spec); err != nil {
		return nil, err
	}
	if _, err := resource.ParseHostCertificateAuthorities(spec.HostCertificateAuthorities); err != nil {
		return nil, err
	}
	return s.profiles.UpdateAccessProfile(ctx, resource.UpdateAccessProfileCommand{
		WorkspaceID:      principal.WorkspaceID,
		ID:               id,
		ExpectedRevision: expected,
		Spec:             spec,
		ActorID:          principal.UserID,
		Now:              time.Now().UTC(),
	})
}

// ErrCredentialRotationUnsupported is returned when a profile holds no
// SecretRef to rotate (an agent profile authenticates itself).
var ErrCredentialRotationUnsupported = errors.New("access profile has no rotatable credential")

// RotateAccessProfileCredential pins the profile to another version of the
// secret it already references (ADR-064). secretVersion 0 means the newest
// version that is not retired. It creates a new profile revision under the
// same optimistic-concurrency rule as UpdateAccessProfile; queued and running
// Operations keep the revision they captured.
func (s *AccessProfileService) RotateAccessProfileCredential(ctx context.Context, principal domain.Principal, id resource.ID, expected, secretVersion uint64) (*resource.AccessProfileRevision, error) {
	if err := authorizeProfileOwner(principal); err != nil {
		return nil, err
	}
	profile, err := s.profiles.GetAccessProfile(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if profile.DeletedAt != nil {
		return nil, resource.ErrAccessProfileNotFound
	}
	if profile.CurrentRevision != expected {
		return nil, resource.ErrConflict
	}
	current, err := s.profiles.GetAccessProfileRevision(ctx, principal.WorkspaceID, id, expected)
	if err != nil {
		return nil, err
	}
	spec := current.Spec
	if spec.Connector == resource.ConnectorAgent || spec.Credential.ID == "" {
		return nil, ErrCredentialRotationUnsupported
	}
	if s.secretReader == nil {
		return nil, errors.New("access profile secret validation is unavailable")
	}
	if secretVersion == 0 {
		versions, verr := s.secretReader.Versions(ctx, principal, spec.Credential.ID)
		if verr != nil {
			return nil, errors.New("access profile SecretRef is unavailable")
		}
		for _, version := range versions {
			if version.RetiredAt == nil && version.Ref.Version > secretVersion {
				secretVersion = version.Ref.Version
			}
		}
	}
	spec.Credential.Version = secretVersion
	return s.UpdateAccessProfile(ctx, principal, id, expected, spec)
}

// SubmitOperation creates an Operation of one task on the given hosts
// (ADR-081).
func (s *OperationService) SubmitOperation(ctx context.Context, principal domain.Principal, hostIDs []resource.ID, request TaskRequest) (*resource.Operation, error) {
	operation, err := s.builder.newOperation(ctx, principal, hostIDs, request)
	if err != nil {
		return nil, err
	}
	if err = s.linkRetry(ctx, principal, operation, request.RetryOf); err != nil {
		return nil, err
	}
	if err = s.createOperation(ctx, operation); err != nil {
		return nil, err
	}
	return operation, nil
}

// newOperation checks a submission and builds the Operation, held for
// approval when the policy asks for it, without storing it.
func (s *operationBuilder) newOperation(ctx context.Context, principal domain.Principal, hostIDs []resource.ID, request TaskRequest) (*resource.Operation, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	task, err := request.Task.Normalized()
	if err != nil {
		return nil, err
	}
	definition, err := task.Definition()
	if err != nil {
		return nil, err
	}
	if definition.Internal {
		return nil, errInternalTask(task.Name)
	}
	// A bad command is reported as such, before the policy refuses it.
	if definition.ExecutionPolicy {
		if err = domain.ValidateArgv(task.Argv()); err != nil {
			return nil, err
		}
	}
	if err = task.CheckPolicy(s.rules.policy()); err != nil {
		return nil, err
	}
	if definition.Elevation && !principal.Role.Allows(domain.PermissionRunsElevate) {
		return nil, domain.ErrPermissionDenied
	}
	targets, err := s.operationTargetsFor(ctx, principal, hostIDs, definition.Connectors...)
	if err != nil {
		return nil, err
	}
	if definition.Elevation {
		if err = s.elevateTargets(ctx, principal.WorkspaceID, task, targets); err != nil {
			return nil, err
		}
	}
	operation, err := resource.NewOperation(principal.WorkspaceID, resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID},
		resource.OperationSpec{Targets: targets, Task: task, Concurrency: request.Concurrency, Retry: request.Retry}, s.rules.now())
	if err != nil {
		return nil, err
	}
	if task.NeedsApproval(s.rules.approval, len(targets)) {
		ttl := s.rules.approval.TTL
		if ttl <= 0 {
			ttl = time.Hour
		}
		if err = operation.RequireApproval(s.rules.now().Add(ttl)); err != nil {
			return nil, err
		}
	}
	return operation, nil
}

// errInternalTask refuses a submitted or scheduled task that only the
// controller creates.
func errInternalTask(name string) error {
	return fmt.Errorf("%w: %s cannot be submitted", resource.ErrInvalidResource, name)
}

// elevateTargets replaces each target's Access Profile with the one the task
// names, which must be an enabled SSH profile that is not the Host's own.
func (s *operationBuilder) elevateTargets(ctx context.Context, workspaceID domain.WorkspaceID, task resource.TaskSpec, targets []resource.OperationTargetSpec) error {
	input, err := task.PrepareInput()
	if err != nil {
		return err
	}
	profile, err := s.profiles.GetAccessProfile(ctx, workspaceID, input.Profile)
	if err != nil {
		return err
	}
	if profile.DeletedAt != nil {
		return resource.ErrAccessProfileNotFound
	}
	revision, err := s.profiles.GetAccessProfileRevision(ctx, workspaceID, profile.ID, profile.CurrentRevision)
	if err != nil {
		return err
	}
	if !revision.Spec.Enabled || revision.Spec.Connector != resource.ConnectorSSH {
		return fmt.Errorf("%w: the sudo profile must be an enabled SSH Access Profile", domain.ErrInvalidInput)
	}
	for i := range targets {
		if targets[i].AccessProfileID == profile.ID {
			return fmt.Errorf("%w: host %s already uses that Access Profile; the sudo profile must be a separate one", domain.ErrInvalidInput, targets[i].DisplayName)
		}
		targets[i].AccessProfileID, targets[i].AccessProfileRevision = profile.ID, profile.CurrentRevision
	}
	return nil
}

func (s *OperationService) SubmitOperationForRule(ctx context.Context, principal domain.Principal, rule domain.TargetRule,
	expectTargetsHash string, request TaskRequest) (*resource.Operation, error) {
	ids, err := s.targets.ruleHosts(ctx, principal, rule, expectTargetsHash)
	if err != nil {
		return nil, err
	}
	return s.SubmitOperation(ctx, principal, ids, request)
}

func (s *targetResolver) ruleHosts(ctx context.Context, principal domain.Principal, rule domain.TargetRule, expectTargetsHash string) ([]resource.ID, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	set, err := s.resolveTargetsFor(ctx, principal, rule)
	if err != nil {
		return nil, err
	}
	// The whole rule is refused when one matched host is out of reach, naming
	// its environment; a host is never silently left out of a run.
	matchedEnvironments := make([]int, len(set.Matched))
	for i, host := range set.Matched {
		matchedEnvironments[i] = host.Metadata.EnvironmentID
	}
	if err = requireInEnvironments(ctx, s.environments, principal, domain.PermissionRunsExecute, matchedEnvironments...); err != nil {
		return nil, err
	}
	if expectTargetsHash != "" && expectTargetsHash != set.TargetsHash {
		return nil, resource.ErrTargetsChanged
	}
	if len(set.Matched) == 0 {
		return nil, fmt.Errorf("%w: the target rule matches no hosts", domain.ErrInvalidInput)
	}
	ids := make([]resource.ID, len(set.Matched))
	for i, host := range set.Matched {
		ids[i] = host.Metadata.ID
	}
	return ids, nil
}

func (s *OperationService) GetOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Operation, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	execute, err := s.mayShowOutput(ctx, principal, op)
	if err != nil {
		return nil, err
	}
	if !execute {
		return redactOperation(op), nil
	}
	return withoutPlanKey(op), nil
}

// redactOperation removes the task input and captured output, which can
// carry secrets, for principals who may only read operations. This matches
// the legacy runs API, which shows output only to callers allowed to execute
// (AUDIT S-04). State, timing, exit codes and error classes stay visible.
func redactOperation(op *resource.Operation) *resource.Operation {
	redacted := *op
	redacted.Spec.Task = op.Spec.Task.Redacted()
	redacted.Status.Targets = make([]resource.OperationTarget, len(op.Status.Targets))
	for i, target := range op.Status.Targets {
		if target.Result != nil {
			result := *target.Result
			result.Output, result.Stdout, result.Stderr = "", "", ""
			target.Result = &result
		}
		target.Live = nil
		redacted.Status.Targets[i] = target
	}
	return &redacted
}

// ExportOperation returns a finished Operation with its stored output as one
// document (ADR-066). Output can carry secrets, so it needs the permission to
// execute runs, as the output endpoint does; the export is audited before the
// data is returned, and refused when it cannot be recorded.
func (s *OperationService) ExportOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.OperationExport, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if !principal.Role.Allows(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if !op.IsTerminal() {
		return nil, resource.ErrOperationNotFinished
	}
	if err := s.operations.RecordOperationExport(ctx, principal.WorkspaceID, op.ID, len(op.Status.Targets)); err != nil {
		return nil, fmt.Errorf("record Operation export: %w", err)
	}
	return &resource.OperationExport{ExportedAt: time.Now().UTC(), Operation: withoutPlanKey(op)}, nil
}

// TargetOutput returns one output stream of one Operation target: live
// while a detached command runs, final afterwards. Output can carry
// secrets, so only principals allowed to execute runs may read it, as with
// GetOperation's unredacted view (AUDIT S-04).
func (s *OperationService) TargetOutput(ctx context.Context, principal domain.Principal, id, hostID resource.ID, stream resource.OutputStream, from int64) (*resource.TargetOutput, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if !principal.Scoped() && !principal.Role.Allows(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	if (stream != resource.StreamStdout && stream != resource.StreamStderr) || from < 0 {
		return nil, fmt.Errorf("%w: stream must be stdout or stderr", domain.ErrInvalidInput)
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if principal.Scoped() {
		if execute, err := s.mayShowOutput(ctx, principal, op); err != nil {
			return nil, err
		} else if !execute {
			return nil, domain.ErrPermissionDenied
		}
	}
	for _, target := range op.Status.Targets {
		if target.Spec.HostID == hostID {
			output := target.OutputOf(op.ID, stream, from)
			return &output, nil
		}
	}
	return nil, resource.ErrOperationNotFound
}

func (s *HostService) GetHost(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Host, error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if !principal.SeesEnvironment(host.Metadata.EnvironmentID) {
		return nil, resource.ErrHostNotFound // a token's other environments do not exist for it (ADR-111 §5)
	}
	return host, nil
}

// HostDetail is a Host with the latest facts it reported. Facts is null when
// none are stored; it is an observation, not part of the Host's spec or status.
type HostDetail struct {
	resource.Host
	Facts *resource.HostFacts `json:"facts"`
}

// GetHostDetail reads a Host and its facts with the authority of a Host read.
func (s *HostService) GetHostDetail(ctx context.Context, principal domain.Principal, id resource.ID) (*HostDetail, error) {
	host, err := s.GetHost(ctx, principal, id)
	if err != nil {
		return nil, err
	}
	detail := &HostDetail{Host: *host}
	if s.factHistory == nil {
		return detail, nil
	}
	facts, err := s.factHistory.GetHostFacts(ctx, principal.WorkspaceID, id)
	if errors.Is(err, resource.ErrHostFactsNotFound) {
		return detail, nil
	}
	if err != nil {
		return nil, err
	}
	detail.Facts = facts
	return detail, nil
}

// HostFactsHistory is a Host's facts as they changed, newest first. Each item
// is the first observation of a state, so its collection time says when the
// change was seen.
type HostFactsHistory struct {
	Items []resource.HostFacts `json:"items"`
}

// GetHostFactsHistory reads a Host's fact history with the authority of a Host
// read. The history is bounded, so it is returned whole.
func (s *HostService) GetHostFactsHistory(ctx context.Context, principal domain.Principal, id resource.ID) (*HostFactsHistory, error) {
	if _, err := s.GetHost(ctx, principal, id); err != nil {
		return nil, err
	}
	result := &HostFactsHistory{Items: []resource.HostFacts{}}
	if s.factHistory == nil {
		return result, nil
	}
	items, err := s.factHistory.ListHostFactsHistory(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	result.Items = items
	return result, nil
}

// HostPackages is the latest package inventory of a Host. Inventory is null
// when none is stored, which says nothing about what is installed.
type HostPackages struct {
	Inventory *resource.HostPackages `json:"inventory"`
}

// GetHostPackages reads a Host's inventory with the authority of a Host read.
func (s *HostService) GetHostPackages(ctx context.Context, principal domain.Principal, id resource.ID) (*HostPackages, error) {
	if _, err := s.GetHost(ctx, principal, id); err != nil {
		return nil, err
	}
	result := &HostPackages{}
	if s.inventory == nil {
		return result, nil
	}
	inventory, err := s.inventory.GetHostPackages(ctx, principal.WorkspaceID, id)
	if errors.Is(err, resource.ErrHostPackagesNotFound) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	result.Inventory = inventory
	return result, nil
}

// CancelOperation asks a run to stop. Whoever started it may, while they hold
// runs:execute somewhere; anyone else needs it in the environment of every host
// the run has now (ADR-112 §3). A caller without runs:execute in the workspace
// role gets the run without arguments and output, as GetOperation does.
func (s *OperationService) CancelOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Operation, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return nil, domain.ErrPermissionDenied
	}
	for attempt := 0; attempt < 8; attempt++ {
		op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
		if err != nil {
			return nil, err
		}
		hostIDs := make([]resource.ID, len(op.Spec.Targets))
		for i, target := range op.Spec.Targets {
			hostIDs[i] = target.HostID
		}
		started := op.CreatedBy.UserID == principal.UserID && op.CreatedBy.APITokenID == principal.APITokenID
		if err = requireStopWork(ctx, s.scope.environments, s.scope.hosts, principal, started, hostIDs, domain.PermissionRunsExecute); err != nil {
			return nil, err
		}
		if op.Status.CancelAsked {
			return s.shownTo(ctx, principal, op)
		}
		expected := op.Revision
		if err = op.RequestCancel(s.builder.rules.now()); err != nil {
			return nil, err
		}
		if err = s.operations.UpdateOperation(ctx, op, expected); err == nil {
			return s.shownTo(ctx, principal, op)
		}
		if !errors.Is(err, resource.ErrConflict) {
			return nil, err
		}
	}
	return nil, resource.ErrConflict
}

// shownTo is op as principal may read it: without arguments and output unless
// they may run commands where it ran.
func (s *OperationService) shownTo(ctx context.Context, principal domain.Principal, op *resource.Operation) (*resource.Operation, error) {
	execute, err := s.mayShowOutput(ctx, principal, op)
	if err != nil {
		return nil, err
	}
	if !execute {
		return redactOperation(op), nil
	}
	return withoutPlanKey(op), nil
}

// ApproveOperation releases a run that waits for approval to the queue
// (ADR-066). Only an owner other than the run's initiator may decide; the
// decision is audited with the decider as actor.
func (s *OperationService) ApproveOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Operation, error) {
	return s.decideApproval(ctx, principal, id, func(op *resource.Operation, now time.Time) (*resource.ConfigPolicyDecision, error) {
		decision, err := s.applyService.checkApplyApproval(ctx, principal, op)
		if err != nil {
			return nil, err
		}
		return decision, op.Approve(principal.UserID, now)
	})
}

// RejectOperation cancels a run that waits for approval; nothing has run.
func (s *OperationService) RejectOperation(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.Operation, error) {
	return s.decideApproval(ctx, principal, id, func(op *resource.Operation, now time.Time) (*resource.ConfigPolicyDecision, error) {
		return nil, op.Reject(principal.UserID, now)
	})
}

func (s *OperationService) decideApproval(ctx context.Context, principal domain.Principal, id resource.ID,
	decide func(*resource.Operation, time.Time) (*resource.ConfigPolicyDecision, error)) (*resource.Operation, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(domain.PermissionRunsApprove) {
		return nil, domain.ErrPermissionDenied
	}
	op, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if op.Status.State != resource.OperationPendingApproval || op.Status.Approval == nil {
		return nil, resource.ErrNotPendingApproval
	}
	if op.CreatedBy.UserID == principal.UserID {
		return nil, resource.ErrSelfApproval
	}
	now := s.builder.rules.now()
	expected := op.Revision
	if now.After(op.Status.Approval.ExpiresAt) {
		// The window is closed: cancel instead of approving, so a late approval never starts a run.
		if err = op.ExpireApproval(now); err != nil {
			return nil, err
		}
		if err = s.operations.DecideOperationApproval(domain.WithAuditActor(context.WithoutCancel(ctx), domain.AuditActor{Source: "system"}), op, expected, nil); err != nil && !errors.Is(err, resource.ErrConflict) {
			return nil, err
		}
		return nil, resource.ErrApprovalExpired
	}
	decision, err := decide(op, now)
	if err != nil {
		return nil, err
	}
	if err = s.operations.DecideOperationApproval(ctx, op, expected, decision); err != nil {
		return nil, err
	}
	decided, err := s.operations.GetOperation(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	return withoutPlanKey(decided), nil
}

// TrustHostKeys pins SSH host key fingerprints for a Host (AUDIT/10b §2).
// Trusting keys decides where an owner's credential may be presented, so it
// is owner-only, like binding a credential (AUDIT S-02).
//
// The caller must name the exact fingerprints it reviewed: approving
// "whatever is observed now" would trust keys that changed between review
// and approval. expectedGeneration is the Host spec generation the caller
// saw; status updates from the controller do not change it, so approval does
// not race them. A Host that already trusts keys needs replace, so a changed
// key is never accepted by accident.
func (s *HostService) TrustHostKeys(ctx context.Context, principal domain.Principal, id resource.ID, expectedGeneration uint64,
	fingerprints []string, replace bool) (*resource.Host, error) {
	if err := authorizeProfileOwner(principal); err != nil {
		return nil, err
	}
	if len(fingerprints) == 0 {
		return nil, fmt.Errorf("%w: name the host key fingerprints to trust", domain.ErrInvalidInput)
	}
	if err := s.scope.guardHost(ctx, principal.WorkspaceID, id); err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 5; attempt++ {
		host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, id)
		if err != nil {
			return nil, err
		}
		if host.Metadata.Generation != expectedGeneration {
			return nil, resource.ErrConflict
		}
		err = s.hosts.TrustHostKeys(ctx, resource.TrustHostKeysCommand{
			WorkspaceID:      principal.WorkspaceID,
			ID:               id,
			ExpectedRevision: host.Metadata.Revision,
			Fingerprints:     fingerprints,
			Replace:          replace,
			Source:           "owner",
			Now:              time.Now().UTC(),
		})
		if errors.Is(err, resource.ErrConflict) {
			continue // a status write landed in between; the generation check above decides
		}
		if err != nil {
			return nil, err
		}
		return s.hosts.GetHost(ctx, principal.WorkspaceID, id)
	}
	return nil, resource.ErrConflict
}

// authorizeManagedHost needs inventory write in the whole workspace: what
// groups and host relationships need, which no environment role grants.
func authorizeManagedHost(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(domain.PermissionInventoryWrite) {
		return domain.ErrPermissionDenied
	}
	return nil
}
func authorizeProfileOwner(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(domain.PermissionAccessProfilesManage) {
		return ErrAccessProfileOwnerRequired
	}
	return nil
}

func (s *AccessProfileService) validateSecretReference(ctx context.Context, principal domain.Principal, spec resource.AccessProfileSpec) error {
	if spec.Connector == resource.ConnectorAgent {
		return nil // the agent authenticates itself; the profile holds no SecretRef
	}
	if s.secretReader == nil {
		return errors.New("access profile secret validation is unavailable")
	}
	metadata, err := s.secretReader.Describe(ctx, principal, spec.Credential.ID)
	if err != nil || metadata.Purpose != secrets.PurposeSSHCredential || metadata.RetiredAt != nil {
		return errors.New("access profile SecretRef is unavailable")
	}
	versions, err := s.secretReader.Versions(ctx, principal, spec.Credential.ID)
	if err != nil {
		return errors.New("access profile SecretRef is unavailable")
	}
	for _, version := range versions {
		if version.Ref.Version == spec.Credential.Version && version.RetiredAt == nil {
			return nil
		}
	}
	return errors.New("access profile SecretRef version is unavailable")
}
