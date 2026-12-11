package api

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

// ComplianceClient reads compliance baseline packs and reports (ADR-093). It is separate
// from Client, like ScheduleClient.
type ComplianceClient interface {
	ListCompliancePacks(ctx context.Context) ([]CompliancePack, error)
	GetComplianceReport(ctx context.Context, query ComplianceQuery) (ComplianceReport, error)
}

var _ ComplianceClient = (*HTTPClient)(nil)

// CompliancePack is a built-in baseline with its configuration document.
type CompliancePack struct {
	Name     string            `json:"name" yaml:"name"`
	Title    string            `json:"title" yaml:"title"`
	Warnings []string          `json:"warnings,omitempty" yaml:"warnings,omitempty"`
	Checks   []ComplianceCheck `json:"checks" yaml:"checks"`
	Document string            `json:"document" yaml:"document"`
}

// ComplianceCheck is one check of a pack and what it does not prove.
type ComplianceCheck struct {
	ID           string           `json:"id" yaml:"id"`
	Title        string           `json:"title" yaml:"title"`
	DoesNotProve string           `json:"doesNotProve" yaml:"doesNotProve"`
	Items        []ComplianceItem `json:"items" yaml:"items"`
}

// ComplianceItem is a configuration item of a check.
type ComplianceItem struct {
	ID       string         `json:"id" yaml:"id"`
	Type     string         `json:"type" yaml:"type"`
	Spec     map[string]any `json:"spec" yaml:"spec"`
	Requires []string       `json:"requires,omitempty" yaml:"requires,omitempty"`
}

// ListCompliancePacks returns the packs built into the server.
func (c *HTTPClient) ListCompliancePacks(ctx context.Context) ([]CompliancePack, error) {
	var list struct {
		Items []CompliancePack `json:"items"`
	}
	err := c.get(ctx, managedPath("compliance-packs"), &list)
	return list.Items, err
}

// ComplianceQuery selects what a report covers.
type ComplianceQuery struct {
	Pack          string
	EnvironmentID int
	HostID        string
	Cursor        string
}

// ComplianceReport is what drift checks say about the checks of a pack.
type ComplianceReport struct {
	Pack              string                  `json:"pack" yaml:"pack"`
	GeneratedAt       time.Time               `json:"generatedAt" yaml:"generatedAt"`
	Incomplete        bool                    `json:"incomplete" yaml:"incomplete"`
	IncompleteReasons []string                `json:"incompleteReasons,omitempty" yaml:"incompleteReasons,omitempty"`
	Environments      []ComplianceEnvironment `json:"environments" yaml:"environments"`
	Hosts             []ComplianceHost        `json:"hosts" yaml:"hosts"`
	NextCursor        string                  `json:"nextCursor,omitempty" yaml:"nextCursor,omitempty"`
}

// ComplianceEnvironment counts the results of one environment.
type ComplianceEnvironment struct {
	EnvironmentID int               `json:"environmentId" yaml:"environmentId"`
	Name          string            `json:"name,omitempty" yaml:"name,omitempty"`
	Hosts         int               `json:"hosts" yaml:"hosts"`
	Checks        []ComplianceCount `json:"checks" yaml:"checks"`
}

// ComplianceCount counts the hosts by result of one check.
type ComplianceCount struct {
	CheckID string `json:"checkId" yaml:"checkId"`
	Pass    int    `json:"pass" yaml:"pass"`
	Fail    int    `json:"fail" yaml:"fail"`
	Unknown int    `json:"unknown" yaml:"unknown"`
}

// ComplianceHost is the results of one host.
type ComplianceHost struct {
	HostID        string                  `json:"hostId" yaml:"hostId"`
	Name          string                  `json:"name" yaml:"name"`
	EnvironmentID int                     `json:"environmentId" yaml:"environmentId"`
	Environment   string                  `json:"environment,omitempty" yaml:"environment,omitempty"`
	Checks        []ComplianceCheckResult `json:"checks" yaml:"checks"`
}

// ComplianceCheckResult is one check on one host.
type ComplianceCheckResult struct {
	CheckID      string               `json:"checkId" yaml:"checkId"`
	Title        string               `json:"title" yaml:"title"`
	DoesNotProve string               `json:"doesNotProve" yaml:"doesNotProve"`
	Result       string               `json:"result" yaml:"result"`
	Reason       string               `json:"reason,omitempty" yaml:"reason,omitempty"`
	Items        []ComplianceEvidence `json:"items" yaml:"items"`
}

// ComplianceEvidence is what is known of one item, and where it comes from.
type ComplianceEvidence struct {
	ItemID           string     `json:"itemId" yaml:"itemId"`
	Status           string     `json:"status" yaml:"status"`
	Reason           string     `json:"reason,omitempty" yaml:"reason,omitempty"`
	ErrorClass       string     `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
	AssignmentID     string     `json:"assignmentId,omitempty" yaml:"assignmentId,omitempty"`
	AssignmentName   string     `json:"assignmentName,omitempty" yaml:"assignmentName,omitempty"`
	AssignmentItemID string     `json:"assignmentItemId,omitempty" yaml:"assignmentItemId,omitempty"`
	ConfigurationID  string     `json:"configurationId,omitempty" yaml:"configurationId,omitempty"`
	Revision         uint64     `json:"revision,omitempty" yaml:"revision,omitempty"`
	PlanID           string     `json:"planId,omitempty" yaml:"planId,omitempty"`
	OperationID      string     `json:"operationId,omitempty" yaml:"operationId,omitempty"`
	ObservedAt       *time.Time `json:"observedAt,omitempty" yaml:"observedAt,omitempty"`
}

// GetComplianceReport returns one page of a report.
func (c *HTTPClient) GetComplianceReport(ctx context.Context, query ComplianceQuery) (ComplianceReport, error) {
	values := url.Values{"pack": {query.Pack}}
	if query.EnvironmentID != 0 {
		values.Set("environment", strconv.Itoa(query.EnvironmentID))
	}
	if query.HostID != "" {
		values.Set("host", query.HostID)
	}
	if query.Cursor != "" {
		values.Set("cursor", query.Cursor)
	}
	var report ComplianceReport
	err := c.get(ctx, withQuery(managedPath("compliance-report"), values), &report)
	return report, err
}
