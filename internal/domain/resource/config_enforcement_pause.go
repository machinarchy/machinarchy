package resource

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Maintenance windows and suppression (vision F3). A pause stops enforcement
// of one assignment, or for a suppression of one Host of it, for a bounded
// time. Drift is still checked and shown; only the re-apply waits. A pause
// never lengthens what an owner approved and fails in the safe direction: with
// none set, enforcement behaves as before.
const (
	// PauseWindow is a maintenance window set ahead of time.
	PauseWindow = "window"
	// PauseSuppression stops enforcement from the moment it is set.
	PauseSuppression = "suppression"

	// MaxPauseWindow and MaxPauseSuppression bound how long a pause lasts.
	MaxPauseWindow      = 7 * 24 * time.Hour
	MaxPauseSuppression = 30 * 24 * time.Hour
	// MaxPauseLead is how far ahead a window may start.
	MaxPauseLead = 366 * 24 * time.Hour
	// MaxPausesPerAssignment bounds the pauses an assignment holds that have not ended.
	MaxPausesPerAssignment = 20
	// MaxPauseReason is the longest reason, in bytes.
	MaxPauseReason = 200
)

// ConfigEnforcementPause is one window or suppression.
type ConfigEnforcementPause struct {
	ID           ID                 `json:"id"`
	WorkspaceID  domain.WorkspaceID `json:"workspaceId"`
	AssignmentID ID                 `json:"assignmentId"`
	Kind         string             `json:"kind"`
	// HostID limits a suppression to one Host; empty means the whole assignment.
	HostID           ID        `json:"hostId,omitempty"`
	StartsAt         time.Time `json:"startsAt"`
	EndsAt           time.Time `json:"endsAt"`
	Reason           string    `json:"reason"`
	CreatedBy        int       `json:"createdBy"`
	CreatedByTokenID int       `json:"createdByTokenId,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
}

// NewConfigEnforcementPause validates and builds a pause made at now. A
// suppression starts at now whatever start is given.
func NewConfigEnforcementPause(workspaceID domain.WorkspaceID, assignmentID ID, kind string, hostID ID, start, end time.Time, reason string, createdBy, tokenID int, now time.Time) (*ConfigEnforcementPause, error) {
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	now = now.UTC()
	if kind == PauseSuppression {
		start = now
	}
	pause := &ConfigEnforcementPause{ID: id, WorkspaceID: workspaceID, AssignmentID: assignmentID, Kind: kind, HostID: hostID,
		StartsAt: start.UTC(), EndsAt: end.UTC(), Reason: strings.TrimSpace(reason), CreatedBy: createdBy, CreatedByTokenID: tokenID, CreatedAt: now}
	if err := pause.Validate(); err != nil {
		return nil, err
	}
	return pause, nil
}

// Validate checks a pause before it is stored.
func (p *ConfigEnforcementPause) Validate() error {
	invalid := func(why string) error { return fmt.Errorf("%w: config enforcement pause: %s", ErrInvalidResource, why) }
	if p == nil || p.ID.Validate() != nil || p.AssignmentID.Validate() != nil || p.WorkspaceID <= 0 || p.CreatedBy <= 0 || p.CreatedAt.IsZero() {
		return invalid("invalid")
	}
	if p.HostID != "" && p.HostID.Validate() != nil {
		return invalid("invalid host")
	}
	if p.Reason == "" || len(p.Reason) > MaxPauseReason || strings.ContainsFunc(p.Reason, unicode.IsControl) {
		return invalid(fmt.Sprintf("a reason of 1 to %d characters without control characters is required", MaxPauseReason))
	}
	if p.StartsAt.IsZero() || !p.EndsAt.After(p.StartsAt) || !p.EndsAt.After(p.CreatedAt) {
		return invalid("it must end after it starts and in the future")
	}
	switch p.Kind {
	case PauseWindow:
		if p.HostID != "" {
			return invalid("a maintenance window covers the whole assignment")
		}
		if p.EndsAt.Sub(p.StartsAt) > MaxPauseWindow || p.StartsAt.Sub(p.CreatedAt) > MaxPauseLead {
			return invalid("a window lasts at most 7 days and starts within a year")
		}
	case PauseSuppression:
		if p.EndsAt.Sub(p.StartsAt) > MaxPauseSuppression {
			return invalid("a suppression lasts at most 30 days")
		}
	default:
		return invalid("kind must be window or suppression")
	}
	return nil
}

// Active reports whether the pause holds at the given time.
func (p ConfigEnforcementPause) Active(at time.Time) bool {
	return !at.Before(p.StartsAt) && at.Before(p.EndsAt)
}

// ErrConfigEnforcementPauseNotFound: the assignment has no such pause.
var ErrConfigEnforcementPauseNotFound = errors.New("config enforcement pause not found")

// ConfigEnforcementPauseRepository stores windows and suppressions.
type ConfigEnforcementPauseRepository interface {
	// CreateConfigEnforcementPause stores the pause, audited, after dropping
	// those of the assignment that ended. It fails with ErrConfigAssignmentNotFound,
	// or ErrInvalidResource when the assignment already holds MaxPausesPerAssignment.
	CreateConfigEnforcementPause(ctx context.Context, pause *ConfigEnforcementPause) error
	// ListConfigEnforcementPauses returns the pauses that end after the given
	// time, soonest first.
	ListConfigEnforcementPauses(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID ID, endsAfter time.Time) ([]ConfigEnforcementPause, error)
	// DeleteConfigEnforcementPause ends a pause early, audited.
	DeleteConfigEnforcementPause(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, id ID) error
}
