package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ConfigurationText is a document with the files that contentFile: names in it.
// File is the name of the document, for the answer.
type ConfigurationText struct {
	Document string      `json:"document"`
	File     string      `json:"file,omitempty"`
	Files    []NamedFile `json:"files,omitempty"`
}

// ConfigurationClient is the Configurations and Config Assignments surface of
// the managed API (ADR-076). A server that predates them answers with 404.
type ConfigurationClient interface {
	ListConfigurations(ctx context.Context, cursor string) (Page[Configuration], error)
	// GetConfiguration finds a Configuration by ID or name.
	GetConfiguration(ctx context.Context, ref string) (*Configuration, error)
	CreateConfiguration(ctx context.Context, name string, document ConfigurationText, source *ConfigSource,
		review *ConfigReview) (*Configuration, error)
	DeleteConfiguration(ctx context.Context, id string, latest uint64) error
	ListConfigurationRevisions(ctx context.Context, ref, cursor string) (Page[ConfigurationRevision], error)
	GetConfigurationRevision(ctx context.Context, ref string, number uint64) (*ConfigurationRevision, error)
	// GetConfigurationRevisionByDigest takes "sha256:" and the full digest.
	GetConfigurationRevisionByDigest(ctx context.Context, ref, digest string) (*ConfigurationRevision, error)
	// ValidateConfiguration checks a document as create does and stores nothing.
	ValidateConfiguration(ctx context.Context, document ConfigurationText) (*ConfigurationCheck, error)
	// PublishConfigurationRevision adds the revision after latest, the highest
	// the caller saw. With a source, a document that revision latest already
	// holds publishes nothing and returns it.
	PublishConfigurationRevision(ctx context.Context, id string, latest uint64, document ConfigurationText, source *ConfigSource, review *ConfigReview) (*ConfigurationRevision, error)

	ListConfigAssignments(ctx context.Context, cursor string) (Page[ConfigAssignment], error)
	// GetConfigAssignment finds an assignment by ID or name.
	GetConfigAssignment(ctx context.Context, ref string) (*ConfigAssignment, error)
	// CreateConfigAssignment and UpdateConfigAssignment bind the rule to the
	// previewed hosts with expectTargetsHash.
	CreateConfigAssignment(ctx context.Context, name string, spec ConfigAssignmentSpec, expectTargetsHash string) (*ConfigAssignment, error)
	UpdateConfigAssignment(ctx context.Context, id string, version uint64, spec ConfigAssignmentSpec, expectTargetsHash string) (*ConfigAssignment, error)
	DeleteConfigAssignment(ctx context.Context, id string, version uint64) error
	// PromoteConfigAssignment moves the assignment to the revision from pins,
	// RollbackConfigAssignment to an earlier one; both then plan it.
	PromoteConfigAssignment(ctx context.Context, id string, version uint64, from, expectTargetsHash string) (*ConfigMove, error)
	RollbackConfigAssignment(ctx context.Context, id string, version, to uint64, expectTargetsHash string) (*ConfigMove, error)
	// ApproveConfigEnforcement is an owner's standing approval of an enforce
	// assignment at the version they reviewed (ADR-078 §3).
	ApproveConfigEnforcement(ctx context.Context, id string, version uint64) (*ConfigAssignment, error)

	// PauseConfigEnforcement sets a maintenance window or a suppression;
	// ResumeConfigEnforcement ends one early (vision F3).
	PauseConfigEnforcement(ctx context.Context, assignment string, pause ConfigPauseSpec) (*ConfigPause, error)
	ResumeConfigEnforcement(ctx context.Context, assignment, pauseID string) error

	// PlanConfigAssignment and GetConfigPlan observe hosts and read what was
	// found (ADR-078).
	PlanConfigAssignment(ctx context.Context, assignment string) (*ConfigPlan, error)
	// ListConfigPlans pages through plans, newest first; an empty assignment
	// is every assignment.
	ListConfigPlans(ctx context.Context, assignment, cursor string) (Page[ConfigPlanSummary], error)
	GetConfigPlan(ctx context.Context, id string) (*ConfigPlan, error)
	// GetConfigAssignmentDrift and GetHostDrift read what the periodic drift
	// checks found (vision F1).
	GetConfigAssignmentDrift(ctx context.Context, assignment string) (*ConfigDrift, error)
	// GetConfigAllowList reads what the hosts of an assignment must allow.
	GetConfigAllowList(ctx context.Context, assignment string) (*ConfigAllowList, error)
	GetHostDrift(ctx context.Context, host string) (*HostDrift, error)
	// ExplainHost and ExplainConfigItem say why a Host, or one item of an
	// assignment, is as it is (vision H1).
	ExplainHost(ctx context.Context, host string) (*Explanation, error)
	ExplainConfigItem(ctx context.Context, assignment, item string) (*Explanation, error)
	// ConfigPlanProvenance and RunProvenance trace a plan, or the plan a run
	// applied, to its revision and the people behind it.
	ConfigPlanProvenance(ctx context.Context, plan string) (*Provenance, error)
	RunProvenance(ctx context.Context, run string) (*Provenance, error)
	// ApplyConfigPlan changes the hosts as a plan showed; GetConfigApply reads
	// the latest apply of a plan.
	ApplyConfigPlan(ctx context.Context, plan, hash string) (*ConfigApply, error)
	GetConfigApply(ctx context.Context, plan string) (*ConfigApply, error)
	// StartConfigRollout applies a plan in batches (ADR-085).
	StartConfigRollout(ctx context.Context, plan, hash string, settings ConfigRolloutSettings) (*ConfigApply, error)
	// ListConfigRollouts pages through rollouts, newest first; an empty state
	// is every state.
	ListConfigRollouts(ctx context.Context, state, cursor string) (Page[ConfigRolloutSummary], error)
	GetConfigRollout(ctx context.Context, id string) (*ConfigRollout, error)
	// ChangeConfigRollout does one of pause, resume, abort, approve or reject.
	ChangeConfigRollout(ctx context.Context, id, action string, stage int) (*ConfigRollout, error)
}

var _ ConfigurationClient = (*HTTPClient)(nil)

// Configuration is a named list of immutable revisions.
type Configuration struct {
	ID             string    `json:"id" yaml:"id"`
	Name           string    `json:"name" yaml:"name"`
	LatestRevision uint64    `json:"latestRevision" yaml:"latestRevision"`
	CreatedAt      time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy      int       `json:"createdBy" yaml:"createdBy"`
}

// ConfigurationRevision is one version; lists leave Document out.
type ConfigurationRevision struct {
	ConfigurationID string `json:"configurationId" yaml:"configurationId"`
	Number          uint64 `json:"number" yaml:"number"`
	Document        any    `json:"document,omitempty" yaml:"document,omitempty"`
	// TextHidden says that the caller may not read the document; Items then
	// says what it is about.
	TextHidden bool             `json:"textHidden,omitempty" yaml:"textHidden,omitempty"`
	Items      []ConfigItemName `json:"itemNames,omitempty" yaml:"itemNames,omitempty"`
	SHA256     string           `json:"sha256" yaml:"sha256"`
	CreatedAt  time.Time        `json:"createdAt" yaml:"createdAt"`
	CreatedBy  int              `json:"createdBy" yaml:"createdBy"`
	// Source is the commit the publisher says the document came from.
	Source *ConfigSource `json:"source,omitempty" yaml:"source,omitempty"`
	// Review is who the publisher says reviewed the document.
	Review *ConfigReview `json:"review,omitempty" yaml:"review,omitempty"`
}

// ConfigItemName says what an item is about, without its text.
type ConfigItemName struct {
	ID     string `json:"id" yaml:"id"`
	Type   string `json:"type" yaml:"type"`
	Target string `json:"target,omitempty" yaml:"target,omitempty"`
}

// ConfigurationCheck describes a document that create would accept.
type ConfigurationCheck struct {
	Items            int    `json:"items" yaml:"items"`
	SecretReferences int    `json:"secretReferences" yaml:"secretReferences"`
	SHA256           string `json:"sha256" yaml:"sha256"`
}

// ConfigReview is the review a publisher reports (ADR-094). The server does not
// verify it.
type ConfigReview struct {
	URL       string   `json:"url" yaml:"url"`
	Approvers []string `json:"approvers" yaml:"approvers"`
}

// ConfigSource is a Git commit a revision was published from (ADR-090). The
// server does not verify it.
type ConfigSource struct {
	Repository string `json:"repository" yaml:"repository"`
	Commit     string `json:"commit" yaml:"commit"`
	Path       string `json:"path" yaml:"path"`
}

// ConfigAssignmentSpec pins one revision to a target rule.
type ConfigAssignmentSpec struct {
	ConfigurationID string     `json:"configurationId" yaml:"configurationId"`
	Revision        uint64     `json:"revision" yaml:"revision"`
	Mode            string     `json:"mode,omitempty" yaml:"mode,omitempty"`
	Targets         TargetRule `json:"targets" yaml:"targets"`
	MaxTargets      int        `json:"maxTargets" yaml:"maxTargets"`
	// MaxBatchSize is the most hosts one apply or rollout batch may change.
	MaxBatchSize int `json:"maxBatchSize,omitempty" yaml:"maxBatchSize,omitempty"`
	// ConfirmEnvironment is the standing confirmation of protected
	// environments; the client sends what the user confirmed.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty" yaml:"confirmEnvironment,omitempty"`
	// LocalConvergence lets agents re-apply a signed catalog on their own.
	LocalConvergence     bool `json:"localConvergence,omitempty" yaml:"localConvergence,omitempty"`
	LocalIntervalSeconds int  `json:"localIntervalSeconds,omitempty" yaml:"localIntervalSeconds,omitempty"`
	LocalWindowSeconds   int  `json:"localWindowSeconds,omitempty" yaml:"localWindowSeconds,omitempty"`
	// WaitForHosts accepts a rule that matches no host yet, for one request.
	// The server never sends it back.
	WaitForHosts bool `json:"waitForHosts,omitempty" yaml:"-"`
}

// AcceptedHost is a host an owner accepted for secret content.
type AcceptedHost struct {
	HostID  string `json:"hostId" yaml:"hostId"`
	Binding string `json:"binding" yaml:"binding"`
}

type ConfigAssignment struct {
	ID                   string `json:"id" yaml:"id"`
	Name                 string `json:"name" yaml:"name"`
	ConfigAssignmentSpec `yaml:",inline"`
	ResourceVersion      uint64         `json:"resourceVersion" yaml:"resourceVersion"`
	CreatedAt            time.Time      `json:"createdAt" yaml:"createdAt"`
	UpdatedAt            time.Time      `json:"updatedAt" yaml:"updatedAt"`
	CreatedBy            int            `json:"createdBy" yaml:"createdBy"`
	UpdatedBy            int            `json:"updatedBy" yaml:"updatedBy"`
	UpdatedByTokenID     int            `json:"updatedByTokenId,omitempty" yaml:"updatedByTokenId,omitempty"`
	AcceptanceRequired   []string       `json:"acceptanceRequired,omitempty" yaml:"acceptanceRequired,omitempty"`
	AcceptedHosts        []AcceptedHost `json:"acceptedHosts,omitempty" yaml:"acceptedHosts,omitempty"`
	// WaitingForHosts says that the assignment waits for its first host.
	WaitingForHosts bool `json:"waitingForHosts,omitempty" yaml:"waitingForHosts,omitempty"`
	// Enforcement is set in enforce mode: whether the assignment acts or waits.
	Enforcement *EnforcementStatus `json:"enforcement,omitempty" yaml:"enforcement,omitempty"`
}

// EnforcementStatus says whether an enforce assignment acts. A State a newer
// server sends is shown as it is, and never as active.
type EnforcementStatus struct {
	State      string     `json:"state" yaml:"state"`
	Message    string     `json:"message,omitempty" yaml:"message,omitempty"`
	ApprovedBy int        `json:"approvedBy,omitempty" yaml:"approvedBy,omitempty"`
	ApprovedAt *time.Time `json:"approvedAt,omitempty" yaml:"approvedAt,omitempty"`
	// Instead of them, when the only owner confirmed it with a fresh code.
	ConfirmedBy   int        `json:"confirmedBy,omitempty" yaml:"confirmedBy,omitempty"`
	ConfirmedAt   *time.Time `json:"confirmedAt,omitempty" yaml:"confirmedAt,omitempty"`
	ConfirmedNote string     `json:"confirmedNote,omitempty" yaml:"confirmedNote,omitempty"`
}

func cursorPath(path, cursor string) string {
	values := url.Values{}
	if cursor != "" {
		values.Set("cursor", cursor)
	}
	return withQuery(path, values)
}

func (c *HTTPClient) ListConfigurations(ctx context.Context, cursor string) (Page[Configuration], error) {
	var page Page[Configuration]
	err := c.get(ctx, cursorPath(managedPath("configurations"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetConfiguration(ctx context.Context, ref string) (*Configuration, error) {
	var configuration Configuration
	if err := c.get(ctx, managedPath("configurations", ref), &configuration); err != nil {
		return nil, err
	}
	return &configuration, nil
}

func (c *HTTPClient) CreateConfiguration(ctx context.Context, name string, document ConfigurationText, source *ConfigSource,
	review *ConfigReview) (*Configuration, error) {
	body := struct {
		Name string `json:"name"`
		ConfigurationText
		Source *ConfigSource `json:"source,omitempty"`
		Review *ConfigReview `json:"review,omitempty"`
	}{name, document, source, review}
	var configuration Configuration
	if err := c.request(ctx, http.MethodPost, managedPath("configurations"), body, &configuration); err != nil {
		return nil, importMistakes(err)
	}
	return &configuration, nil
}

func (c *HTTPClient) ValidateConfiguration(ctx context.Context, document ConfigurationText) (*ConfigurationCheck, error) {
	var check ConfigurationCheck
	if err := c.request(ctx, http.MethodPost, managedPath("configurations", "validate"), document, &check); err != nil {
		return nil, importMistakes(err)
	}
	return &check, nil
}

func (c *HTTPClient) DeleteConfiguration(ctx context.Context, id string, latest uint64) error {
	values := url.Values{"revision": {strconv.FormatUint(latest, 10)}}
	return c.request(ctx, http.MethodDelete, withQuery(managedPath("configurations", id), values), nil, nil)
}

func (c *HTTPClient) ListConfigurationRevisions(ctx context.Context, ref, cursor string) (Page[ConfigurationRevision], error) {
	var page Page[ConfigurationRevision]
	err := c.get(ctx, cursorPath(managedPath("configurations", ref, "revisions"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetConfigurationRevision(ctx context.Context, ref string, number uint64) (*ConfigurationRevision, error) {
	var revision ConfigurationRevision
	if err := c.get(ctx, managedPath("configurations", ref, "revisions", strconv.FormatUint(number, 10)), &revision); err != nil {
		return nil, err
	}
	return &revision, nil
}

func (c *HTTPClient) GetConfigurationRevisionByDigest(ctx context.Context, ref, digest string) (*ConfigurationRevision, error) {
	var revision ConfigurationRevision
	if err := c.get(ctx, managedPath("configurations", ref, "revisions", digest), &revision); err != nil {
		return nil, err
	}
	return &revision, nil
}

func (c *HTTPClient) PublishConfigurationRevision(ctx context.Context, id string, latest uint64, document ConfigurationText,
	source *ConfigSource, review *ConfigReview) (*ConfigurationRevision, error) {
	body := struct {
		ExpectedRevision uint64 `json:"expectedRevision"`
		ConfigurationText
		Source    *ConfigSource `json:"source,omitempty"`
		Review    *ConfigReview `json:"review,omitempty"`
		IfChanged bool          `json:"ifChanged,omitempty"`
	}{latest, document, source, review, source != nil}
	var revision ConfigurationRevision
	if err := c.request(ctx, http.MethodPost, managedPath("configurations", id, "revisions"), body, &revision); err != nil {
		return nil, importMistakes(err)
	}
	return &revision, nil
}

func (c *HTTPClient) ListConfigAssignments(ctx context.Context, cursor string) (Page[ConfigAssignment], error) {
	var page Page[ConfigAssignment]
	err := c.get(ctx, cursorPath(managedPath("config-assignments"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetConfigAssignment(ctx context.Context, ref string) (*ConfigAssignment, error) {
	var assignment ConfigAssignment
	if err := c.get(ctx, managedPath("config-assignments", ref), &assignment); err != nil {
		return nil, err
	}
	return &assignment, nil
}

// configAssignmentBody is a definition as it is written.
type configAssignmentBody struct {
	Name                    string `json:"name,omitempty"`
	ExpectedResourceVersion uint64 `json:"expectedResourceVersion,omitempty"`
	ConfigAssignmentSpec
	ExpectTargetsHash string `json:"expectTargetsHash,omitempty"`
}

func (c *HTTPClient) writeConfigAssignment(ctx context.Context, method, path string, body configAssignmentBody) (*ConfigAssignment, error) {
	body.ConfirmEnvironment = c.confirmedEnvs()
	var assignment ConfigAssignment
	if err := c.request(ctx, method, path, body, &assignment); err != nil {
		return nil, err
	}
	return &assignment, nil
}

func (c *HTTPClient) CreateConfigAssignment(ctx context.Context, name string, spec ConfigAssignmentSpec, expectTargetsHash string) (*ConfigAssignment, error) {
	return c.writeConfigAssignment(ctx, http.MethodPost, managedPath("config-assignments"),
		configAssignmentBody{Name: name, ConfigAssignmentSpec: spec, ExpectTargetsHash: expectTargetsHash})
}

// UpdateConfigAssignment replaces the whole definition at the given resource
// version.
func (c *HTTPClient) UpdateConfigAssignment(ctx context.Context, id string, version uint64, spec ConfigAssignmentSpec, expectTargetsHash string) (*ConfigAssignment, error) {
	return c.writeConfigAssignment(ctx, http.MethodPut, managedPath("config-assignments", id),
		configAssignmentBody{ExpectedResourceVersion: version, ConfigAssignmentSpec: spec, ExpectTargetsHash: expectTargetsHash})
}

// ConfigMove is a promoted or rolled back assignment with its plan, or with
// why no plan was created.
type ConfigMove struct {
	Assignment ConfigAssignment `json:"assignment"`
	Plan       *ConfigPlan      `json:"plan,omitempty"`
	PlanError  string           `json:"planError,omitempty"`
}

type configMoveBody struct {
	ExpectedResourceVersion uint64   `json:"expectedResourceVersion"`
	From                    string   `json:"from,omitempty"`
	To                      uint64   `json:"to,omitempty"`
	ExpectTargetsHash       string   `json:"expectTargetsHash,omitempty"`
	ConfirmEnvironment      []string `json:"confirmEnvironment,omitempty"`
}

func (c *HTTPClient) PromoteConfigAssignment(ctx context.Context, id string, version uint64, from, expectTargetsHash string) (*ConfigMove, error) {
	return c.moveConfigAssignment(ctx, id, "promote",
		configMoveBody{ExpectedResourceVersion: version, From: from, ExpectTargetsHash: expectTargetsHash})
}

func (c *HTTPClient) RollbackConfigAssignment(ctx context.Context, id string, version, to uint64, expectTargetsHash string) (*ConfigMove, error) {
	return c.moveConfigAssignment(ctx, id, "rollback",
		configMoveBody{ExpectedResourceVersion: version, To: to, ExpectTargetsHash: expectTargetsHash})
}

func (c *HTTPClient) moveConfigAssignment(ctx context.Context, id, action string, body configMoveBody) (*ConfigMove, error) {
	body.ConfirmEnvironment = c.confirmedEnvs()
	var moved ConfigMove
	if err := c.request(ctx, http.MethodPost, managedPath("config-assignments", id, action), body, &moved); err != nil {
		return nil, err
	}
	return &moved, nil
}

// ConfigPauseSpec asks for a maintenance window (Kind "window", StartsAt and
// EndsAt) or a suppression (Kind "suppression", EndsAt, optionally one HostID).
type ConfigPauseSpec struct {
	Kind     string     `json:"kind"`
	StartsAt *time.Time `json:"startsAt,omitempty"`
	EndsAt   time.Time  `json:"endsAt"`
	HostID   string     `json:"hostId,omitempty"`
	Reason   string     `json:"reason"`
}

// ConfigPause is a window or suppression that has not ended.
type ConfigPause struct {
	ID        string    `json:"id" yaml:"id"`
	Kind      string    `json:"kind" yaml:"kind"`
	HostID    string    `json:"hostId,omitempty" yaml:"hostId,omitempty"`
	StartsAt  time.Time `json:"startsAt" yaml:"startsAt"`
	EndsAt    time.Time `json:"endsAt" yaml:"endsAt"`
	Reason    string    `json:"reason" yaml:"reason"`
	CreatedBy int       `json:"createdBy" yaml:"createdBy"`
}

// PauseConfigEnforcement sets a window or suppression on the assignment.
func (c *HTTPClient) PauseConfigEnforcement(ctx context.Context, assignment string, pause ConfigPauseSpec) (*ConfigPause, error) {
	var created ConfigPause
	if err := c.request(ctx, http.MethodPost, managedPath("config-assignments", assignment, "pauses"), pause, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

// ResumeConfigEnforcement ends a pause early.
func (c *HTTPClient) ResumeConfigEnforcement(ctx context.Context, assignment, pauseID string) error {
	return c.request(ctx, http.MethodDelete, managedPath("config-assignments", assignment, "pauses", pauseID), nil, nil)
}

// ApproveConfigEnforcement approves enforcement of the assignment as it is at version.
func (c *HTTPClient) ApproveConfigEnforcement(ctx context.Context, id string, version uint64) (*ConfigAssignment, error) {
	var assignment ConfigAssignment
	body := struct {
		ExpectedResourceVersion uint64 `json:"expectedResourceVersion"`
	}{version}
	if err := c.request(ctx, http.MethodPost, managedPath("config-assignments", id, "approval"), body, &assignment); err != nil {
		return nil, err
	}
	return &assignment, nil
}

func (c *HTTPClient) DeleteConfigAssignment(ctx context.Context, id string, version uint64) error {
	values := url.Values{"resourceVersion": {strconv.FormatUint(version, 10)}}
	return c.request(ctx, http.MethodDelete, withQuery(managedPath("config-assignments", id), values), nil, nil)
}
