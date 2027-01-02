package resource

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Paging bounds for list queries. Lists use keyset pagination: a page holds at
// most Limit items and NextCursor resumes after the last one.
const (
	DefaultPageSize = 100
	MaxPageSize     = 500
)

// PageLimit clamps a requested page size.
func PageLimit(limit int) int {
	if limit <= 0 {
		return DefaultPageSize
	}
	if limit > MaxPageSize {
		return MaxPageSize
	}
	return limit
}

// HostListFilter selects managed Hosts in one workspace, ordered by ID.
// Zero values mean "no filter".
type HostListFilter struct {
	WorkspaceID   domain.WorkspaceID
	EnvironmentID int
	Phase         HostPhase
	After         ID
	Limit         int
	// Labels narrows the page to Hosts that satisfy every constraint,
	// evaluated in the database (see domain.Selector.LabelConstraints).
	Labels []domain.LabelConstraint
	// Lookup, when not empty, keeps only Hosts whose ID or name (ignoring
	// case) is in it.
	Lookup []string
}

// OperationListFilter selects Operations in one workspace, newest first.
type OperationListFilter struct {
	WorkspaceID domain.WorkspaceID
	States      []OperationState // empty means any; otherwise one of these
	HostID      ID
	RetryOf     ID // only the runs that retry this one
	// Environments, when not nil, keeps only the runs whose Hosts all exist
	// and are in one of these environments now. Empty but not nil keeps none.
	Environments  []int
	CreatedAfter  time.Time
	CreatedBefore time.Time
	After         string // opaque cursor from OperationSummary.Cursor
	Limit         int

	// HostEnvironments also fills OperationSummary.HostEnvironments.
	HostEnvironments bool
}

// OperationSummary is the list view of an Operation. It never contains output.
// The store fills the fields that are not serialized, and the service decides
// what of them the caller may see: a list that forgets to ask shows nothing.
type OperationSummary struct {
	ID ID `json:"id"`
	// Task is the task's name.
	Task        string              `json:"task"`
	State       OperationState      `json:"state"`
	CreatedBy   ActorRef            `json:"createdBy"`
	CancelAsked bool                `json:"cancelRequested"`
	CreatedAt   time.Time           `json:"createdAt"`
	StartedAt   *time.Time          `json:"startedAt,omitempty"`
	FinishedAt  *time.Time          `json:"finishedAt,omitempty"`
	Targets     map[TargetState]int `json:"targets"`
	// ApprovalDecision is approved, rejected or expired once a run that needed
	// approval has one; empty while it waits, and for a run that needed none.
	ApprovalDecision string `json:"approvalDecision,omitempty"`
	// ScheduleID and ScheduledFor are set on an Operation a schedule created.
	ScheduleID   ID         `json:"scheduleId,omitempty"`
	ScheduledFor *time.Time `json:"scheduledFor,omitempty"`
	// Title is the command, for who may see the arguments of this run; other
	// tasks have none. See CommandTitle for its form.
	Title string `json:"title,omitempty"`
	// TitleHidden says there is a command that the caller may not see.
	TitleHidden bool `json:"titleHidden,omitempty"`
	// Template is set when a run template built the run.
	Template *RunTemplateRef `json:"template,omitempty"`
	// CreatedByName is the username behind CreatedBy, for who may list the
	// members, and for that person.
	CreatedByName string `json:"createdByName,omitempty"`

	// Requested says that the author had no right to run it and asked an owner.
	Requested bool `json:"requested,omitempty"`

	// Command is the title before anyone asked who reads it.
	Command string `json:"-"`
	// CreatedByUsername is the name before anyone asked who reads it.
	CreatedByUsername string `json:"-"`
	// HostEnvironments are the environments the run's Hosts are in now, 0 for
	// a Host that is deleted or in none.
	HostEnvironments []int `json:"-"`
	// Cursor resumes a listing after this Operation.
	Cursor string `json:"-"`
}

// OperationCursor encodes the stored sort key of an Operation. The created_at
// text is kept verbatim so the cursor compares exactly like the stored rows.
func OperationCursor(createdAt string, id ID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdAt + "\x00" + string(id)))
}

// ParseOperationCursor reverses OperationCursor.
func ParseOperationCursor(cursor string) (createdAt string, id ID, err error) {
	createdAt, id, err = ParseTimeCursor(cursor)
	if err != nil || id.Validate() != nil {
		return "", "", fmt.Errorf("%w: invalid cursor", ErrInvalidResource)
	}
	return createdAt, id, nil
}

// ParseTimeCursor is ParseOperationCursor for rows whose ID is not a resource
// ID, such as agents. It carries its sort key, so a row that was deleted since
// does not end the list.
func ParseTimeCursor(cursor string) (at string, id ID, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", "", fmt.Errorf("%w: invalid cursor", ErrInvalidResource)
	}
	at, rawID, ok := strings.Cut(string(raw), "\x00")
	if !ok || at == "" || rawID == "" || !utf8.Valid(raw) || strings.Contains(rawID, "\x00") {
		return "", "", fmt.Errorf("%w: invalid cursor", ErrInvalidResource)
	}
	return at, ID(rawID), nil
}

// Page is one page of a list response.
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}
