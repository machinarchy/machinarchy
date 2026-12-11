package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ConfigPolicyClient is the config policy surface of the managed API
// (ADR-089). A server that predates config policies answers with 404.
type ConfigPolicyClient interface {
	ListConfigPolicies(ctx context.Context, cursor string) (Page[ConfigPolicy], error)
	// GetConfigPolicy finds a config policy by ID or name.
	GetConfigPolicy(ctx context.Context, ref string) (*ConfigPolicy, error)
	CreateConfigPolicy(ctx context.Context, name, document string) (*ConfigPolicy, error)
	// PublishConfigPolicyRevision adds the revision after latest, the highest
	// the caller saw.
	PublishConfigPolicyRevision(ctx context.Context, id string, latest uint64, document string) (*ConfigPolicyRevision, error)
	ListConfigPolicyRevisions(ctx context.Context, ref, cursor string) (Page[ConfigPolicyRevision], error)
	GetConfigPolicyRevision(ctx context.Context, ref string, number uint64) (*ConfigPolicyRevision, error)
	DeleteConfigPolicy(ctx context.Context, id string, latest uint64) error
	// TestConfigPolicy says what a document would block if it were enforced.
	// It changes nothing (ADR-092 §6).
	TestConfigPolicy(ctx context.Context, document string) (*ConfigPolicyTestResult, error)
	// ListConfigPolicyDecisions returns the decisions about an assignment,
	// newest first (ADR-092 §5).
	ListConfigPolicyDecisions(ctx context.Context, assignmentID string) ([]ConfigPolicyDecision, error)
}

var _ ConfigPolicyClient = (*HTTPClient)(nil)

// ConfigPolicy is a named list of immutable revisions of rules.
type ConfigPolicy struct {
	ID             string    `json:"id" yaml:"id"`
	Name           string    `json:"name" yaml:"name"`
	LatestRevision uint64    `json:"latestRevision" yaml:"latestRevision"`
	CreatedAt      time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy      int       `json:"createdBy" yaml:"createdBy"`
}

// ConfigPolicyRevision is one revision; lists leave Document out.
type ConfigPolicyRevision struct {
	PolicyID  string    `json:"policyId" yaml:"policyId"`
	Number    uint64    `json:"number" yaml:"number"`
	Mode      string    `json:"mode,omitempty" yaml:"mode,omitempty"`
	Document  any       `json:"document,omitempty" yaml:"document,omitempty"`
	SHA256    string    `json:"sha256" yaml:"sha256"`
	CreatedAt time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy int       `json:"createdBy" yaml:"createdBy"`
}

func (c *HTTPClient) ListConfigPolicies(ctx context.Context, cursor string) (Page[ConfigPolicy], error) {
	var page Page[ConfigPolicy]
	err := c.get(ctx, cursorQuery(managedPath("config-policies"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetConfigPolicy(ctx context.Context, ref string) (*ConfigPolicy, error) {
	var policy ConfigPolicy
	if err := c.get(ctx, managedPath("config-policies", ref), &policy); err != nil {
		return nil, err
	}
	return &policy, nil
}

func (c *HTTPClient) CreateConfigPolicy(ctx context.Context, name, document string) (*ConfigPolicy, error) {
	body := struct {
		Name     string `json:"name"`
		Document string `json:"document"`
	}{name, document}
	var policy ConfigPolicy
	if err := c.request(ctx, http.MethodPost, managedPath("config-policies"), body, &policy); err != nil {
		return nil, err
	}
	return &policy, nil
}

func (c *HTTPClient) PublishConfigPolicyRevision(ctx context.Context, id string, latest uint64, document string) (*ConfigPolicyRevision, error) {
	body := struct {
		ExpectedRevision uint64 `json:"expectedRevision"`
		Document         string `json:"document"`
	}{latest, document}
	var revision ConfigPolicyRevision
	if err := c.request(ctx, http.MethodPost, managedPath("config-policies", id, "revisions"), body, &revision); err != nil {
		return nil, err
	}
	return &revision, nil
}

func (c *HTTPClient) ListConfigPolicyRevisions(ctx context.Context, ref, cursor string) (Page[ConfigPolicyRevision], error) {
	var page Page[ConfigPolicyRevision]
	err := c.get(ctx, cursorQuery(managedPath("config-policies", ref, "revisions"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetConfigPolicyRevision(ctx context.Context, ref string, number uint64) (*ConfigPolicyRevision, error) {
	var revision ConfigPolicyRevision
	if err := c.get(ctx, managedPath("config-policies", ref, "revisions", strconv.FormatUint(number, 10)), &revision); err != nil {
		return nil, err
	}
	return &revision, nil
}

func (c *HTTPClient) DeleteConfigPolicy(ctx context.Context, id string, latest uint64) error {
	values := url.Values{"revision": {strconv.FormatUint(latest, 10)}}
	return c.request(ctx, http.MethodDelete, withQuery(managedPath("config-policies", id), values), nil, nil)
}

// ConfigPolicyTestResult is what a document that is not published would do to
// the assignments as they are now.
type ConfigPolicyTestResult struct {
	Assignments        []ConfigPolicyTestAssignment `json:"assignments" yaml:"assignments"`
	TotalAssignments   int                          `json:"totalAssignments" yaml:"totalAssignments"`
	MoreAssignments    int                          `json:"moreAssignments" yaml:"moreAssignments"`
	BlockedAssignments int                          `json:"blockedAssignments" yaml:"blockedAssignments"`
}

// ConfigPolicyTestAssignment is the answer for one assignment.
type ConfigPolicyTestAssignment struct {
	AssignmentID      string                      `json:"assignmentId" yaml:"assignmentId"`
	Name              string                      `json:"name" yaml:"name"`
	ConfigurationID   string                      `json:"configurationId" yaml:"configurationId"`
	Revision          uint64                      `json:"revision" yaml:"revision"`
	Violations        []ConfigPolicyTestViolation `json:"violations" yaml:"violations"`
	TotalViolations   int                         `json:"totalViolations" yaml:"totalViolations"`
	BlockedHosts      []ConfigPolicyTestHost      `json:"blockedHosts" yaml:"blockedHosts"`
	TotalBlockedHosts int                         `json:"totalBlockedHosts" yaml:"totalBlockedHosts"`
}

// ConfigPolicyTestViolation names a broken rule of the tested document.
type ConfigPolicyTestViolation struct {
	RuleID string `json:"ruleId" yaml:"ruleId"`
	Check  string `json:"check" yaml:"check"`
	ItemID string `json:"itemId,omitempty" yaml:"itemId,omitempty"`
}

// ConfigPolicyTestHost is a host that would be blocked.
type ConfigPolicyTestHost struct {
	HostID string `json:"hostId" yaml:"hostId"`
	Name   string `json:"name" yaml:"name"`
}

func (c *HTTPClient) TestConfigPolicy(ctx context.Context, document string) (*ConfigPolicyTestResult, error) {
	body := struct {
		Document string `json:"document"`
	}{document}
	var result ConfigPolicyTestResult
	if err := c.request(ctx, http.MethodPost, managedPath("config-policy-tests"), body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ConfigPolicyDecision is what the enforcing revisions said when hosts of an
// assignment were about to be changed.
type ConfigPolicyDecision struct {
	ID                string                     `json:"id" yaml:"id"`
	AssignmentID      string                     `json:"assignmentId" yaml:"assignmentId"`
	AssignmentVersion uint64                     `json:"assignmentVersion" yaml:"assignmentVersion"`
	PlanID            string                     `json:"planId,omitempty" yaml:"planId,omitempty"`
	Path              string                     `json:"path" yaml:"path"`
	Outcome           string                     `json:"outcome" yaml:"outcome"`
	Actor             PlanActor                  `json:"actor" yaml:"actor"`
	DecidedAt         time.Time                  `json:"decidedAt" yaml:"decidedAt"`
	Policies          []ConfigPolicyEvaluation   `json:"policies" yaml:"policies"`
	Violations        []ConfigPolicyViolation    `json:"violations" yaml:"violations"`
	TotalViolations   int                        `json:"totalViolations" yaml:"totalViolations"`
	Hosts             []ConfigPolicyDecisionHost `json:"hosts" yaml:"hosts"`
}

// ConfigPolicyDecisionHost is a host that was to be changed.
type ConfigPolicyDecisionHost struct {
	HostID        string `json:"hostId" yaml:"hostId"`
	Name          string `json:"name" yaml:"name"`
	EnvironmentID int    `json:"environmentId" yaml:"environmentId"`
	Blocked       bool   `json:"blocked" yaml:"blocked"`
}

func (c *HTTPClient) ListConfigPolicyDecisions(ctx context.Context, assignmentID string) ([]ConfigPolicyDecision, error) {
	var decisions []ConfigPolicyDecision
	err := c.get(ctx, managedPath("config-assignments", assignmentID, "decisions"), &decisions)
	return decisions, err
}
