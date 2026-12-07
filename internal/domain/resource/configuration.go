package resource

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// ModeDetect observes and records drift without changing a Host (ADR-078 §1).
// It is the only mode offered: enforce is not implemented.
const ModeDetect = "detect"

// Configuration is a named list of immutable numbered revisions (ADR-076).
type Configuration struct {
	ID          ID     `json:"id"`
	WorkspaceID int    `json:"workspaceId"`
	Name        string `json:"name"`
	// LatestRevision is the highest published number. Nothing follows it: an
	// assignment pins a number (ADR-076 rule 3).
	LatestRevision uint64    `json:"latestRevision"`
	CreatedAt      time.Time `json:"createdAt"`
	CreatedBy      int       `json:"createdBy"`
}

// ConfigurationRevision is one version of a Configuration. It is never edited.
type ConfigurationRevision struct {
	ConfigurationID ID     `json:"configurationId"`
	WorkspaceID     int    `json:"workspaceId"`
	Number          uint64 `json:"number"`
	// Document is the canonical form; SHA256 is its digest in hexadecimal
	// (ADR-077 §4). It holds secret references, never values.
	Document  json.RawMessage `json:"document"`
	SHA256    string          `json:"sha256"`
	CreatedAt time.Time       `json:"createdAt"`
	CreatedBy int             `json:"createdBy"`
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
}

// ConfigAssignment is a stored assignment.
type ConfigAssignment struct {
	ID          ID     `json:"id"`
	WorkspaceID int    `json:"workspaceId"`
	Name        string `json:"name"`
	ConfigAssignmentSpec
	// ResourceVersion guards concurrent changes; Revision is the pinned
	// Configuration revision.
	ResourceVersion uint64    `json:"resourceVersion"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	CreatedBy       int       `json:"createdBy"`
	// UpdatedBy is who last created or changed it (ADR-078 §3).
	UpdatedBy int `json:"updatedBy"`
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

// Validate checks the spec and fills an omitted mode. It does not check that
// the revision or any target exists.
func (s *ConfigAssignmentSpec) Validate() error {
	if s.Mode == "" {
		s.Mode = ModeDetect
	}
	switch {
	case s.ConfigurationID.Validate() != nil:
		return fmt.Errorf("%w: an assignment needs a configuration ID", domain.ErrInvalidInput)
	case s.Revision < 1:
		return fmt.Errorf("%w: an assignment pins a revision number", domain.ErrInvalidInput)
	case s.Mode != ModeDetect:
		return fmt.Errorf("%w: the only supported mode is %q", domain.ErrInvalidInput, ModeDetect)
	case s.MaxTargets < 1 || s.MaxTargets > MaxOperationTargets:
		return fmt.Errorf("%w: an assignment needs maxTargets from 1 to %d", domain.ErrInvalidInput, MaxOperationTargets)
	}
	return s.Targets.Validate()
}
