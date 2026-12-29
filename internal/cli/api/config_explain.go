package api

import (
	"context"
	"time"
)

// Explanation says why a Host, or one configuration item, is as it is. Each
// entry is one assignment on one Host.
type Explanation struct {
	HostID        string         `json:"hostId,omitempty" yaml:"hostId,omitempty"`
	ItemID        string         `json:"itemId,omitempty" yaml:"itemId,omitempty"`
	AuditIncluded bool           `json:"auditIncluded" yaml:"auditIncluded"`
	Entries       []ExplainEntry `json:"entries" yaml:"entries"`
	Truncated     bool           `json:"truncated,omitempty" yaml:"truncated,omitempty"`
}

// ExplainEntry is one assignment on one Host.
type ExplainEntry struct {
	HostID     string            `json:"hostId" yaml:"hostId"`
	HostName   string            `json:"hostName" yaml:"hostName"`
	Assignment ExplainAssignment `json:"assignment" yaml:"assignment"`
	Revision   ExplainRevision   `json:"revision" yaml:"revision"`
	Matched    bool              `json:"matched" yaml:"matched"`
	// Desired are the items of Revision, with secret references and no values.
	// TextHidden says that the caller may not read them; Items then says what
	// they are about.
	Desired    []map[string]any `json:"desired" yaml:"desired"`
	TextHidden bool             `json:"textHidden,omitempty" yaml:"textHidden,omitempty"`
	Items      []ConfigItemName `json:"itemNames,omitempty" yaml:"itemNames,omitempty"`
	LastPlan   *ExplainPlan     `json:"lastPlan,omitempty" yaml:"lastPlan,omitempty"`
	LastApply  *ExplainApply    `json:"lastApply,omitempty" yaml:"lastApply,omitempty"`
	Reasons    []ExplainReason  `json:"reasons" yaml:"reasons"`
}

// ExplainAssignment is the assignment of an entry and who last changed it.
type ExplainAssignment struct {
	ID        string       `json:"id" yaml:"id"`
	Name      string       `json:"name" yaml:"name"`
	Mode      string       `json:"mode" yaml:"mode"`
	Version   uint64       `json:"version" yaml:"version"`
	UpdatedAt time.Time    `json:"updatedAt" yaml:"updatedAt"`
	UpdatedBy int          `json:"updatedBy" yaml:"updatedBy"`
	Events    []AuditEvent `json:"events,omitempty" yaml:"events,omitempty"`
}

// ExplainRevision identifies a configuration revision and who published it.
type ExplainRevision struct {
	ConfigurationID string    `json:"configurationId" yaml:"configurationId"`
	Number          uint64    `json:"number" yaml:"number"`
	SHA256          string    `json:"sha256" yaml:"sha256"`
	CreatedAt       time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy       int       `json:"createdBy" yaml:"createdBy"`
	// Source is the commit the publisher says the document came from.
	Source *ConfigSource `json:"source,omitempty" yaml:"source,omitempty"`
	// Review is who the publisher says reviewed it.
	Review *ConfigReview `json:"review,omitempty" yaml:"review,omitempty"`
}

// ExplainPlan is the newest plan that includes the Host.
type ExplainPlan struct {
	ID        string         `json:"id" yaml:"id"`
	Revision  uint64         `json:"revision" yaml:"revision"`
	CreatedAt time.Time      `json:"createdAt" yaml:"createdAt"`
	CreatedBy PlanActor      `json:"createdBy" yaml:"createdBy"`
	Host      ConfigPlanHost `json:"host" yaml:"host"`
}

// ExplainApply is the newest apply that targets the Host.
type ExplainApply struct {
	PlanID    string          `json:"planId" yaml:"planId"`
	Revision  uint64          `json:"revision" yaml:"revision"`
	CreatedAt time.Time       `json:"createdAt" yaml:"createdAt"`
	CreatedBy PlanActor       `json:"createdBy" yaml:"createdBy"`
	Host      ConfigApplyHost `json:"host" yaml:"host"`
}

// ExplainReason says why something was skipped, failed or is held back. ItemID
// is empty when it concerns the whole Host.
type ExplainReason struct {
	Source    string   `json:"source" yaml:"source"`
	ItemID    string   `json:"itemId,omitempty" yaml:"itemId,omitempty"`
	Class     string   `json:"class" yaml:"class"`
	Message   string   `json:"message,omitempty" yaml:"message,omitempty"`
	BlockedBy []string `json:"blockedBy,omitempty" yaml:"blockedBy,omitempty"`
}

// ExplainHost explains every assignment of a Host.
func (c *HTTPClient) ExplainHost(ctx context.Context, host string) (*Explanation, error) {
	var explanation Explanation
	if err := c.get(ctx, managedPath("hosts", host, "explain"), &explanation); err != nil {
		return nil, err
	}
	return &explanation, nil
}

// ExplainConfigItem explains one item of an assignment on its Hosts.
func (c *HTTPClient) ExplainConfigItem(ctx context.Context, assignment, item string) (*Explanation, error) {
	var explanation Explanation
	if err := c.get(ctx, managedPath("config-assignments", assignment, "items", item, "explain"), &explanation); err != nil {
		return nil, err
	}
	return &explanation, nil
}
