package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Modes of a Config Assignment (ADR-078 §1).
const (
	// ModeDetect observes and records drift without changing a Host.
	ModeDetect = "detect"
	// ModeEnforce is detect, then applies the drifted items, bounded by
	// backoff and an attempt cap (vision F2).
	ModeEnforce = "enforce"
)

var (
	ErrConfigurationNotFound = errors.New("configuration not found")
	// ErrFileNotFound: no configuration names the path.
	ErrFileNotFound                  = errors.New("no configuration names this file")
	ErrConfigurationRevisionNotFound = errors.New("configuration revision not found")
	// ErrConfigurationInUse refuses deleting a Configuration an assignment
	// pins.
	ErrConfigurationInUse       = errors.New("a config assignment uses this configuration")
	ErrConfigAssignmentNotFound = errors.New("config assignment not found")
)

// Configuration is a named list of immutable numbered revisions (ADR-076).
type Configuration struct {
	ID          ID                 `json:"id"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Name        string             `json:"name"`
	// LatestRevision is the highest published number. Nothing follows it: an
	// assignment pins a number (ADR-076 rule 3).
	LatestRevision uint64    `json:"latestRevision"`
	CreatedAt      time.Time `json:"createdAt"`
	CreatedBy      int       `json:"createdBy"`
}

// ConfigurationRevision is one version of a Configuration. It is never edited.
type ConfigurationRevision struct {
	ConfigurationID ID                 `json:"configurationId"`
	WorkspaceID     domain.WorkspaceID `json:"workspaceId"`
	Number          uint64             `json:"number"`
	// Document is the canonical form; SHA256 is its digest in hexadecimal
	// (ADR-077 §4). It holds secret references, never values.
	Document json.RawMessage `json:"document,omitempty" swaggertype:"object"`
	// TextHidden says that there is a document which the caller may not read
	// (ADR-132 §4); Items then says what it is about.
	TextHidden bool             `json:"textHidden,omitempty"`
	Items      []ConfigItemName `json:"itemNames,omitempty"`
	SHA256     string           `json:"sha256"`
	CreatedAt  time.Time        `json:"createdAt"`
	CreatedBy  int              `json:"createdBy"`
	// Source is the commit the publisher says the document came from, absent
	// for a revision published without one (ADR-090).
	Source *ConfigSource `json:"source,omitempty"`
	// Review is who the publisher says reviewed the document, absent for a
	// revision published without a review (ADR-094).
	Review *ConfigReview `json:"review,omitempty"`
}

// ConfigItemName says what an item is about, without its text: everybody who
// may read Configurations may read it.
type ConfigItemName struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Target is what the item manages: the path of a file, the name of a
	// package, service, user or group.
	Target string `json:"target,omitempty"`
}

// ConfigAssignmentSpec binds one Configuration revision to a target rule.
type ConfigAssignmentSpec struct {
	ConfigurationID ID                `json:"configurationId"`
	Revision        uint64            `json:"revision"`
	Mode            string            `json:"mode,omitempty"`
	Targets         domain.TargetRule `json:"targets"`
	// MaxTargets bounds the rule: a larger match is refused, never truncated.
	MaxTargets         int      `json:"maxTargets"`
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
	// MaxBatchSize, if not 0, is the most Hosts one release may change: an
	// apply, or each batch of a rollout including the canary. Detect mode only,
	// since enforce applies are not batched (ADR-085 §6).
	MaxBatchSize int `json:"maxBatchSize,omitempty"`
	// LocalConvergence lets the agent of a Host re-apply a signed catalog of
	// this assignment on its own, between the controller's checks (vision F4,
	// ADR-080 §2). Enforce mode only. LocalIntervalSeconds is the cadence and
	// LocalWindowSeconds the validity of each catalog; Validate fills defaults.
	LocalConvergence     bool `json:"localConvergence,omitempty"`
	LocalIntervalSeconds int  `json:"localIntervalSeconds,omitempty"`
	LocalWindowSeconds   int  `json:"localWindowSeconds,omitempty"`
	// WaitForHosts asks, for this save alone, to accept a rule that matches no
	// Host yet. The rule must then name its environment (ADR-128 §3).
	WaitForHosts bool `json:"-"`
}

// ConfigAssignmentMove says that a change of an assignment's revision is a
// promotion or a rollback (ADR-094 §5), for its audit event.
type ConfigAssignmentMove struct {
	FromRevision uint64
	// SHA256 is the document digest of the new revision.
	SHA256 string
	// SourceID and SourceVersion are the assignment promoted from, at the
	// resource version read. Both are empty for a rollback.
	SourceID      ID
	SourceVersion uint64
}

// ConfigAssignment is a stored assignment.
type ConfigAssignment struct {
	ID          ID                 `json:"id"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Name        string             `json:"name"`
	ConfigAssignmentSpec
	// ResourceVersion guards concurrent changes; Revision is the pinned
	// Configuration revision.
	ResourceVersion uint64    `json:"resourceVersion"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	CreatedBy       int       `json:"createdBy"`
	// UpdatedBy is who last created or changed it (ADR-078 §3).
	UpdatedBy int `json:"updatedBy"`
	// UpdatedByTokenID is the API token of that write, 0 for a session, so
	// that a later Operation cannot act with more than the editor held.
	UpdatedByTokenID int `json:"updatedByTokenId,omitempty"`
	// AcceptanceRequired lists accepted Hosts that are gone or whose
	// connector, endpoint, trust material or agent binding changed since
	// (ADR-079 §2). It is computed when one assignment is read, never stored.
	AcceptanceRequired []ID `json:"acceptanceRequired,omitempty"`
	// AcceptedHosts are the exact Hosts an owner accepted for a revision with
	// secret references (ADR-079 §2). Empty otherwise.
	AcceptedHosts []AcceptedHost `json:"acceptedHosts,omitempty"`
	// WaitingForHosts says that the rule names its environment, matches no Host
	// now and was never checked: it waits for its first server. Computed when
	// one assignment is read, never stored.
	WaitingForHosts bool `json:"waitingForHosts,omitempty"`
	// Enforcement says whether an enforce assignment acts or behaves as detect
	// (ADR-078 §3). Computed when one assignment is read, never stored; nil in detect mode.
	Enforcement *EnforcementStatus `json:"enforcement,omitempty"`
}

// States of an enforce assignment.
const (
	// EnforcementActive: the controller applies drift.
	EnforcementActive = "active"
	// EnforcementAwaitingApproval: it acts as detect until an owner other than
	// the last editor approves it.
	EnforcementAwaitingApproval = "awaiting_approval"
	// EnforcementApprovalOutdated: an approval exists for an earlier version,
	// revision or maxTargets; it acts as detect until approved again.
	EnforcementApprovalOutdated = "approval_outdated"
	// EnforcementHeld: it acts as detect for a reason approval cannot lift.
	EnforcementHeld = "held"
	// EnforcementPaused: a maintenance window or suppression of the whole
	// assignment holds now; it acts as detect until it ends.
	EnforcementPaused = "paused"
)

// EnforcementStatus is the state of an enforce assignment.
type EnforcementStatus struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	// ApprovedBy and ApprovedAt describe the standing approval, when it holds.
	ApprovedBy int        `json:"approvedBy,omitempty"`
	ApprovedAt *time.Time `json:"approvedAt,omitempty"`
	// ConfirmedBy, ConfirmedAt and ConfirmedNote stand instead of them when the
	// only owner confirmed it with a fresh code (ADR-123 §6).
	ConfirmedBy   int        `json:"confirmedBy,omitempty"`
	ConfirmedAt   *time.Time `json:"confirmedAt,omitempty"`
	ConfirmedNote string     `json:"confirmedNote,omitempty"`
}

// AcceptedHost is one accepted Host. Binding identifies its connector,
// endpoint, trust material and agent binding at the time of acceptance.
type AcceptedHost struct {
	HostID  ID     `json:"hostId"`
	Binding string `json:"binding"`
}

// ConfigurationRepository stores Configurations, their immutable revisions and
// the assignments that pin them. Every write is audited.
type ConfigurationRepository interface {
	// CreateConfiguration stores a Configuration with its first revision.
	CreateConfiguration(ctx context.Context, configuration *Configuration, first *ConfigurationRevision) error
	// PublishConfigurationRevision adds the revision numbered one above the
	// latest; revision.Number says which. A stale number is ErrConflict.
	PublishConfigurationRevision(ctx context.Context, revision *ConfigurationRevision) error
	// GetConfiguration finds a Configuration by ID or name.
	GetConfiguration(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*Configuration, error)
	// ListConfigurations returns Configurations ordered by ID, after the given ID.
	ListConfigurations(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]Configuration, error)
	GetConfigurationRevision(ctx context.Context, workspaceID domain.WorkspaceID, configurationID ID, number uint64) (*ConfigurationRevision, error)
	// FindConfigurationRevision returns the highest-numbered revision of the
	// Configuration with the document digest, in hexadecimal.
	FindConfigurationRevision(ctx context.Context, workspaceID domain.WorkspaceID, configurationID ID, digest string) (*ConfigurationRevision, error)
	// ListConfigurationRevisions returns revisions by number, after the given one.
	ListConfigurationRevisions(ctx context.Context, workspaceID domain.WorkspaceID, configurationID ID, after uint64, limit int) ([]ConfigurationRevision, error)
	// DeleteConfiguration removes a Configuration and its revisions, if its
	// latest revision is expected and no assignment uses it.
	DeleteConfiguration(ctx context.Context, workspaceID domain.WorkspaceID, id ID, expected uint64) error

	CreateConfigAssignment(ctx context.Context, assignment *ConfigAssignment) error
	// GetConfigAssignment finds an assignment by ID or name.
	GetConfigAssignment(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*ConfigAssignment, error)
	ListConfigAssignments(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]ConfigAssignment, error)
	// UpdateConfigAssignment replaces the spec, accepted Hosts and last editor
	// of the assignment at resource version expected.
	UpdateConfigAssignment(ctx context.Context, assignment *ConfigAssignment, expected uint64) error
	// MoveConfigAssignment is UpdateConfigAssignment for a promotion or a
	// rollback, which is audited as one. It refuses with
	// ErrConfigPlanInProgress, ErrConfigApplyInProgress or
	// ErrConfigRolloutInProgress while a plan, an apply or a rollout of the
	// assignment is unfinished.
	MoveConfigAssignment(ctx context.Context, assignment *ConfigAssignment, expected uint64, move ConfigAssignmentMove) error
	DeleteConfigAssignment(ctx context.Context, workspaceID domain.WorkspaceID, id ID, expected uint64) error

	// CreateConfigPlan stores a plan with its Operations and, unless nil, what
	// the Config Policies said about it, in one transaction. It
	// refuses with ErrConflict when the assignment is no longer at the planned
	// resource version, and with ErrConfigPlanInProgress while an Operation of
	// an earlier plan of the assignment is unfinished.
	CreateConfigPlan(ctx context.Context, plan *ConfigPlan, operations []*Operation, policies *ConfigPolicyResult) error
	GetConfigPlan(ctx context.Context, workspaceID domain.WorkspaceID, id ID) (*ConfigPlan, error)
	// GetConfigPolicyResult returns what the Config Policies said about a plan,
	// nil when the plan was not evaluated.
	GetConfigPolicyResult(ctx context.Context, workspaceID domain.WorkspaceID, planID ID) (*ConfigPolicyResult, error)
	// GetConfigPlanByOperation finds the plan an Operation observes for.
	GetConfigPlanByOperation(ctx context.Context, workspaceID domain.WorkspaceID, operationID ID) (*ConfigPlan, error)
	// CreateConfigApply stores the config.apply Operations of a plan in one
	// transaction. It refuses with ErrConflict when the assignment is no longer
	// at the planned resource version, with ErrConfigApplyInProgress while an
	// apply of the assignment is unfinished, and with
	// ErrConfigRolloutInProgress while a rollout of it is. Unless nil, the
	// Config Policy decision that allowed the apply is stored with it.
	CreateConfigApply(ctx context.Context, plan *ConfigPlan, operations []*Operation, decision *ConfigPolicyDecision) error
	// ListConfigApplyOperations returns the Operations of the latest apply of a
	// plan, none when it was never applied.
	ListConfigApplyOperations(ctx context.Context, workspaceID domain.WorkspaceID, planID ID) ([]ID, error)
	// ListConfigApplyHistory returns the Operations of every apply of a plan,
	// newest first, also after the plan's assignment was deleted.
	ListConfigApplyHistory(ctx context.Context, workspaceID domain.WorkspaceID, planID ID, limit int) ([]ID, error)
	// GetRecordedConfigPlan, GetRecordedConfigPlanByApplyOperation and
	// GetRecordedRevision read for provenance: they also find applied plans of
	// deleted assignments, and revisions (without their document) of deleted
	// Configurations.
	GetRecordedConfigPlan(ctx context.Context, workspaceID domain.WorkspaceID, id ID) (*ConfigPlan, error)
	GetRecordedConfigPlanByApplyOperation(ctx context.Context, workspaceID domain.WorkspaceID, operationID ID) (*ConfigPlan, error)
	GetRecordedRevision(ctx context.Context, workspaceID domain.WorkspaceID, configurationID ID, number uint64) (*ConfigurationRevision, error)
	// GetConfigPlanByGateOperation finds the plan of the running rollout whose
	// health gate is checking with the Operation.
	GetConfigPlanByGateOperation(ctx context.Context, workspaceID domain.WorkspaceID, operationID ID) (*ConfigPlan, error)
	// GetConfigPlanByApplyOperation finds the plan an Operation applies.
	GetConfigPlanByApplyOperation(ctx context.Context, workspaceID domain.WorkspaceID, operationID ID) (*ConfigPlan, error)
	// ListConfigPlans returns the plans of an assignment, newest first.
	ListConfigPlans(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID ID, limit int) ([]ConfigPlan, error)
	// ListConfigPlanSummaries returns one page of plan summaries, newest first.
	// A bad cursor is ErrInvalidResource.
	ListConfigPlanSummaries(ctx context.Context, filter ConfigPlanListFilter) ([]ConfigPlanSummary, error)
	// GetLatestConfigHostApply returns the ID of the newest apply Operation of
	// an assignment that targets the Host, or ErrConfigApplyNotFound.
	GetLatestConfigHostApply(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, hostID ID) (ID, error)
}

// NewConfiguration builds a Configuration and its first revision.
func NewConfiguration(workspaceID domain.WorkspaceID, name string, parsed *ParsedConfiguration, actor int, now time.Time) (*Configuration, *ConfigurationRevision, error) {
	if err := ValidateConfigurationName(name); err != nil {
		return nil, nil, err
	}
	id, err := NewResourceID()
	if err != nil {
		return nil, nil, err
	}
	configuration := &Configuration{ID: id, WorkspaceID: workspaceID, Name: name, LatestRevision: 1, CreatedAt: now.UTC(), CreatedBy: actor}
	return configuration, NewConfigurationRevision(workspaceID, id, 1, parsed, actor, now), nil
}

// NewConfigurationRevision builds one revision from a parsed document.
func NewConfigurationRevision(workspaceID domain.WorkspaceID, configurationID ID, number uint64, parsed *ParsedConfiguration, actor int, now time.Time) *ConfigurationRevision {
	return &ConfigurationRevision{ConfigurationID: configurationID, WorkspaceID: workspaceID, Number: number,
		Document: parsed.Canonical, SHA256: parsed.SHA256, CreatedAt: now.UTC(), CreatedBy: actor}
}

// NewConfigAssignment builds an assignment from a spec it validates.
func NewConfigAssignment(workspaceID domain.WorkspaceID, name string, spec ConfigAssignmentSpec, actor int, now time.Time) (*ConfigAssignment, error) {
	if err := ValidateConfigurationName(name); err != nil {
		return nil, err
	}
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	return &ConfigAssignment{ID: id, WorkspaceID: workspaceID, Name: name, ConfigAssignmentSpec: spec, ResourceVersion: 1,
		CreatedAt: now.UTC(), UpdatedAt: now.UTC(), CreatedBy: actor, UpdatedBy: actor}, nil
}

// ValidateConfigurationName applies the Host Group name rule to Configuration
// and assignment names (ADR-076 rule 1).
func ValidateConfigurationName(name string) error {
	if len(name) > maxGroupName || !groupNamePattern.MatchString(name) {
		return fmt.Errorf("%w: a name is 1 to %d characters of a-z, 0-9, '_', '.' and '-', starting and ending with a letter or digit", domain.ErrInvalidInput, maxGroupName)
	}
	if _, err := ParseResourceID(name); err == nil {
		return fmt.Errorf("%w: a name cannot have the form of a resource ID", domain.ErrInvalidInput)
	}
	return nil
}

// ExceedsBatchLimit reports that one release of hosts Hosts is more than
// MaxBatchSize allows.
func (s *ConfigAssignmentSpec) ExceedsBatchLimit(hosts int) bool {
	return s.MaxBatchSize > 0 && hosts > s.MaxBatchSize
}

// Validate checks the spec and fills an omitted mode. It does not check that
// the revision or any target exists.
func (s *ConfigAssignmentSpec) Validate() error {
	if s.Mode == "" {
		s.Mode = ModeDetect
	}
	switch {
	case s.ConfigurationID.Validate() != nil:
		return fmt.Errorf("%w: an assignment needs a configuration ID", domain.ErrInvalidInput)
	case s.Revision < 1 || s.Revision > math.MaxInt64: // the stores keep a signed number
		return fmt.Errorf("%w: an assignment pins a revision number", domain.ErrInvalidInput)
	case s.Mode != ModeDetect && s.Mode != ModeEnforce:
		return fmt.Errorf("%w: mode is %q or %q", domain.ErrInvalidInput, ModeDetect, ModeEnforce)
	case s.MaxTargets < 1 || s.MaxTargets > MaxOperationTargets:
		return fmt.Errorf("%w: an assignment needs maxTargets from 1 to %d", domain.ErrInvalidInput, MaxOperationTargets)
	case s.MaxBatchSize < 0 || s.MaxBatchSize > MaxOperationTargets:
		return fmt.Errorf("%w: maxBatchSize is from 1 to %d", domain.ErrInvalidInput, MaxOperationTargets)
	case s.MaxBatchSize != 0 && s.Mode == ModeEnforce:
		return fmt.Errorf("%w: maxBatchSize needs mode %q, since enforce applies are not batched", domain.ErrInvalidInput, ModeDetect)
	case len(s.ConfirmEnvironment) > maxConfirmedNames:
		return fmt.Errorf("%w: confirmEnvironment holds at most %d names", domain.ErrInvalidInput, maxConfirmedNames)
	}
	if err := s.validateLocal(); err != nil {
		return err
	}
	return s.Targets.Validate()
}

// Defaults and bounds of local convergence (agentv1.Catalog limits).
const (
	DefaultLocalInterval = 15 * time.Minute
	DefaultLocalWindow   = time.Hour
	MinLocalInterval     = 5 * time.Minute
	// MaxLocalWindow is the controller's ceiling (ADR-095 §3): a withdrawal
	// reaches an offline Host only when its catalog expires. The agent itself
	// accepts up to agentv1.MaxCatalogLifetime.
	MaxLocalWindow   = 4 * time.Hour
	MaxLocalInterval = MaxLocalWindow / 2
)

// validateLocal checks the local convergence fields and fills their defaults.
// A window shorter than two intervals would let a catalog expire before it
// is re-signed at half its validity and run once.
func (s *ConfigAssignmentSpec) validateLocal() error {
	if !s.LocalConvergence {
		if s.LocalIntervalSeconds != 0 || s.LocalWindowSeconds != 0 {
			return fmt.Errorf("%w: localIntervalSeconds and localWindowSeconds need localConvergence", domain.ErrInvalidInput)
		}
		return nil
	}
	if s.Mode != ModeEnforce {
		return fmt.Errorf("%w: localConvergence needs mode %q", domain.ErrInvalidInput, ModeEnforce)
	}
	if s.LocalIntervalSeconds == 0 {
		s.LocalIntervalSeconds = int(DefaultLocalInterval / time.Second)
	}
	if s.LocalWindowSeconds == 0 {
		s.LocalWindowSeconds = int(DefaultLocalWindow / time.Second)
		if floor := 2 * s.LocalIntervalSeconds; s.LocalWindowSeconds < floor {
			s.LocalWindowSeconds = floor
		}
	}
	interval, window := time.Duration(s.LocalIntervalSeconds)*time.Second, time.Duration(s.LocalWindowSeconds)*time.Second
	switch {
	case interval < MinLocalInterval || interval > MaxLocalInterval:
		return fmt.Errorf("%w: localIntervalSeconds is from %d to %d", domain.ErrInvalidInput, int(MinLocalInterval/time.Second), int(MaxLocalInterval/time.Second))
	case window > MaxLocalWindow || window < 2*interval:
		return fmt.Errorf("%w: localWindowSeconds is at least twice the interval and at most %d (4h)", domain.ErrInvalidInput, int(MaxLocalWindow/time.Second))
	}
	return nil
}
