package api

import (
	"context"
	"time"
)

// ConfigDrift is what the latest periodic drift check of an assignment found.
// State is compliant, drift, error, acknowledged, checking or unknown. Any
// other value a server sends counts as unknown.
type ConfigDrift struct {
	AssignmentID      string                 `json:"assignmentId" yaml:"assignmentId"`
	Name              string                 `json:"name" yaml:"name"`
	State             string                 `json:"state" yaml:"state"`
	AssignmentVersion uint64                 `json:"assignmentVersion" yaml:"assignmentVersion"`
	CheckedVersion    uint64                 `json:"checkedVersion,omitempty" yaml:"checkedVersion,omitempty"`
	CheckedAt         *time.Time             `json:"checkedAt,omitempty" yaml:"checkedAt,omitempty"`
	PlanID            string                 `json:"planId,omitempty" yaml:"planId,omitempty"`
	Message           string                 `json:"message,omitempty" yaml:"message,omitempty"`
	Hosts             []ConfigDriftHost      `json:"hosts" yaml:"hosts"`
	History           []ConfigReconciliation `json:"history" yaml:"history"`
	Suspended         []ConfigSuspendedItem  `json:"suspended" yaml:"suspended"`
	// Pauses are the windows and suppressions that have not ended.
	Pauses []ConfigPause `json:"pauses" yaml:"pauses"`
	// Local is agent-local convergence per Host.
	Local []ConfigLocalHost `json:"local" yaml:"local"`
}

// ConfigLocalHost is the catalog of one Host and what its agent last did with it.
type ConfigLocalHost struct {
	HostID           string     `json:"hostId" yaml:"hostId"`
	Delivery         string     `json:"delivery" yaml:"delivery"`
	NotConverging    bool       `json:"notConvergingLocally" yaml:"notConvergingLocally"`
	ResultCode       string     `json:"resultCode,omitempty" yaml:"resultCode,omitempty"`
	ExpiresAt        time.Time  `json:"expiresAt" yaml:"expiresAt"`
	CatalogSuspended bool       `json:"catalogSuspended" yaml:"catalogSuspended"`
	LastRunAt        *time.Time `json:"lastRunAt,omitempty" yaml:"lastRunAt,omitempty"`
	LastRunStatus    string     `json:"lastRunStatus,omitempty" yaml:"lastRunStatus,omitempty"`
	ChangedItems     []string   `json:"changedItems,omitempty" yaml:"changedItems,omitempty"`
	FailedItems      []string   `json:"failedItems,omitempty" yaml:"failedItems,omitempty"`
	DroppedResults   int        `json:"droppedResults,omitempty" yaml:"droppedResults,omitempty"`
}

// ConfigSuspendedItem is an item enforcement gave up on, with the reason.
type ConfigSuspendedItem struct {
	HostID   string    `json:"hostId" yaml:"hostId"`
	ItemID   string    `json:"itemId" yaml:"itemId"`
	Attempts int       `json:"attempts" yaml:"attempts"`
	Since    time.Time `json:"since" yaml:"since"`
	Reason   string    `json:"reason" yaml:"reason"`
}

// ConfigDriftHost is the class of one Host in the latest check.
type ConfigDriftHost struct {
	HostID       string   `json:"hostId" yaml:"hostId"`
	Name         string   `json:"name" yaml:"name"`
	State        string   `json:"state" yaml:"state"`
	ErrorClass   string   `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
	DriftedItems []string `json:"driftedItems,omitempty" yaml:"driftedItems,omitempty"`
}

// ConfigReconciliation is one drift check; Outcome is observing or refused.
type ConfigReconciliation struct {
	ID                string    `json:"id" yaml:"id"`
	AssignmentVersion uint64    `json:"assignmentVersion" yaml:"assignmentVersion"`
	PlanID            string    `json:"planId,omitempty" yaml:"planId,omitempty"`
	StartedAt         time.Time `json:"startedAt" yaml:"startedAt"`
	Outcome           string    `json:"outcome" yaml:"outcome"`
	Message           string    `json:"message,omitempty" yaml:"message,omitempty"`
}

// HostDrift is what the drift checks found on one Host.
type HostDrift struct {
	HostID      string           `json:"hostId" yaml:"hostId"`
	State       string           `json:"state" yaml:"state"`
	Assignments []HostDriftEntry `json:"assignments" yaml:"assignments"`
}

// HostDriftEntry is the latest check of one assignment on a Host.
type HostDriftEntry struct {
	AssignmentID   string     `json:"assignmentId" yaml:"assignmentId"`
	AssignmentName string     `json:"assignmentName" yaml:"assignmentName"`
	State          string     `json:"state" yaml:"state"`
	CheckedAt      *time.Time `json:"checkedAt,omitempty" yaml:"checkedAt,omitempty"`
	ErrorClass     string     `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
	DriftedItems   []string   `json:"driftedItems,omitempty" yaml:"driftedItems,omitempty"`
	// Local is set when a catalog of the assignment was issued for the Host.
	Local *ConfigLocalHost `json:"local,omitempty" yaml:"local,omitempty"`
}

// GetConfigAssignmentDrift reads the latest drift check of an assignment.
func (c *HTTPClient) GetConfigAssignmentDrift(ctx context.Context, assignment string) (*ConfigDrift, error) {
	var drift ConfigDrift
	if err := c.get(ctx, managedPath("config-assignments", assignment, "drift"), &drift); err != nil {
		return nil, err
	}
	return &drift, nil
}

// GetHostDrift reads what the drift checks found on a Host.
func (c *HTTPClient) GetHostDrift(ctx context.Context, host string) (*HostDrift, error) {
	var drift HostDrift
	if err := c.get(ctx, managedPath("hosts", host, "drift"), &drift); err != nil {
		return nil, err
	}
	return &drift, nil
}
