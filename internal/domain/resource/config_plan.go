package resource

import (
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

var (
	ErrConfigPlanNotFound = errors.New("config plan not found")
	// ErrConfigPlanInProgress refuses a second observation of an assignment
	// while one runs (ADR-078 §4).
	ErrConfigPlanInProgress = errors.New("a plan of this config assignment is still running")
	// ErrConfigPlanNotApplicable: what was reviewed no longer holds, or the
	// plan never became complete. Nothing is sent; a new plan is needed.
	ErrConfigPlanNotApplicable = errors.New("the plan cannot be applied")
	// ErrConfigApplyInProgress refuses a second apply of an assignment while
	// one runs (ADR-078 §4).
	ErrConfigApplyInProgress = errors.New("an apply of this config assignment is still running")
	ErrConfigApplyNotFound   = errors.New("this config plan was never applied")
	ErrConfigItemNotFound    = errors.New("the assignment's revision has no such item")
)

// ConfigPlan records what one requested plan observes (ADR-078 §1). It holds no
// results: they are the results of its config.observe Operations. It holds no
// item content and no fingerprint key.
type ConfigPlan struct {
	ID           ID                 `json:"id"`
	WorkspaceID  domain.WorkspaceID `json:"workspaceId"`
	AssignmentID ID                 `json:"assignmentId"`
	// AssignmentVersion, ConfigurationID, Revision and DocumentSHA256 are what
	// was planned; the assignment may have changed since.
	AssignmentVersion uint64           `json:"assignmentVersion"`
	ConfigurationID   ID               `json:"configurationId"`
	Revision          uint64           `json:"revision"`
	DocumentSHA256    string           `json:"documentSha256"`
	CreatedAt         time.Time        `json:"createdAt"`
	CreatedBy         ActorRef         `json:"createdBy"`
	Items             []ConfigPlanItem `json:"items"`
	Hosts             []ConfigPlanHost `json:"hosts"`
}

// ConfigPlanItem names one item of the planned revision, in document order.
type ConfigPlanItem struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Requires lists the items this one is applied after (ADR-084).
	Requires []string `json:"requires,omitempty"`
}

// ConfigPlanHost is one matched Host.
type ConfigPlanHost struct {
	Target OperationTargetSpec `json:"target"`
	// OperationID observes the Host. Empty when every item is in conflict, so
	// nothing is sent to it.
	OperationID ID                   `json:"operationId,omitempty"`
	Conflicts   []ConfigPlanConflict `json:"conflicts,omitempty"`
	// Excluded says why nothing is sent to a matched Host.
	Excluded string `json:"excluded,omitempty"`
}

// ExcludedAcceptanceRequired: no owner accepted this Host, as it is now, for a
// revision with secret references (ADR-079 §2).
const ExcludedAcceptanceRequired = "acceptance_required"

// ConfigPlanConflict says another assignment that matches the Host has an item
// with the same target, so neither may change it (ADR-076 §5).
type ConfigPlanConflict struct {
	ItemID         string `json:"itemId"`
	AssignmentID   ID     `json:"assignmentId"`
	AssignmentName string `json:"assignmentName"`
	OtherItemID    string `json:"otherItemId"`
}

// ConfigPlanListFilter selects plans of one workspace, newest first. Zero
// values mean "no filter".
type ConfigPlanListFilter struct {
	WorkspaceID  domain.WorkspaceID
	AssignmentID ID
	// After is the nextCursor of the previous page.
	After string
	Limit int
}

// ConfigPlanSummary is a plan in a list. It names no Host, item or result: read
// the plan for them, and its provenance for its applies.
type ConfigPlanSummary struct {
	ID                ID        `json:"id"`
	AssignmentID      ID        `json:"assignmentId"`
	AssignmentVersion uint64    `json:"assignmentVersion"`
	ConfigurationID   ID        `json:"configurationId"`
	Revision          uint64    `json:"revision"`
	DocumentSHA256    string    `json:"documentSha256"`
	CreatedAt         time.Time `json:"createdAt"`
	CreatedBy         ActorRef  `json:"createdBy"`
	// Items and Hosts count what the plan covers.
	Items int `json:"items"`
	Hosts int `json:"hosts"`
	// Applied is true once the plan has been applied, whatever the outcome.
	Applied bool `json:"applied"`
	// Cursor resumes a listing after this plan.
	Cursor string `json:"-"`
}
