package api

import "context"

// ComplianceClient reads compliance baseline packs (ADR-093). It is separate
// from Client, like ScheduleClient.
type ComplianceClient interface {
	ListCompliancePacks(ctx context.Context) ([]CompliancePack, error)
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
