package resource

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Bounds of Host Relationships (ADR-091 §5).
const (
	MaxHostRelationships = 1000
	// MaxHostRelationshipsPerHost counts those naming a Host at either end.
	MaxHostRelationshipsPerHost = 100
)

var (
	ErrHostRelationshipNotFound  = errors.New("host relationship not found")
	ErrHostRelationshipLimit     = fmt.Errorf("a workspace has at most %d host relationships", MaxHostRelationships)
	ErrHostRelationshipHostLimit = fmt.Errorf("a Host is named by at most %d host relationships", MaxHostRelationshipsPerHost)
)

// relationshipService is the pattern of the {unit} placeholder in the program
// allow list.
var relationshipService = regexp.MustCompile(`^[A-Za-z0-9@_.:-]{1,256}$`)

// HostRelationshipEnd is a Host, optionally narrowed to one service on it. The
// service is a label: nothing checks that the unit exists.
type HostRelationshipEnd struct {
	HostID  ID     `json:"hostId"`
	Service string `json:"service,omitempty"`
}

// HostRelationship says that From depends on To (ADR-091 §1). It is declared
// by an operator, and is created and deleted, never edited.
type HostRelationship struct {
	ID          ID                  `json:"id"`
	WorkspaceID domain.WorkspaceID  `json:"workspaceId"`
	From        HostRelationshipEnd `json:"from"`
	To          HostRelationshipEnd `json:"to"`
	CreatedAt   time.Time           `json:"createdAt"`
	CreatedBy   int                 `json:"createdBy"`
}

// NewHostRelationship returns a valid relationship with a new ID.
func NewHostRelationship(workspaceID domain.WorkspaceID, from, to HostRelationshipEnd, createdBy int, now time.Time) (*HostRelationship, error) {
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	relationship := &HostRelationship{ID: id, WorkspaceID: workspaceID, From: from, To: to, CreatedAt: now.UTC(), CreatedBy: createdBy}
	if err := relationship.Validate(); err != nil {
		return nil, err
	}
	return relationship, nil
}

// Validate checks the shape; that both Hosts exist is checked on write.
func (r HostRelationship) Validate() error {
	if r.ID.Validate() != nil || r.WorkspaceID <= 0 {
		return fmt.Errorf("%w: host relationship needs an ID and a workspace", ErrInvalidResource)
	}
	for _, end := range []HostRelationshipEnd{r.From, r.To} {
		if end.HostID.Validate() != nil {
			return fmt.Errorf("%w: each end of a host relationship needs a Host ID", ErrInvalidResource)
		}
		if end.Service != "" && !relationshipService.MatchString(end.Service) {
			return fmt.Errorf("%w: service must be a unit name of at most 256 letters, digits or @_.:-", ErrInvalidResource)
		}
	}
	if r.From == r.To {
		return fmt.Errorf("%w: the two ends of a host relationship must differ", ErrInvalidResource)
	}
	return nil
}

// HostRelationshipRepository persists Host Relationships. Each write is
// audited in its transaction, and deleting a Host deletes those naming it.
type HostRelationshipRepository interface {
	// CreateHostRelationship returns ErrHostNotFound when an end names no Host
	// of the workspace and ErrAlreadyExists when the pair is already declared.
	CreateHostRelationship(context.Context, *HostRelationship) error
	// ListHostRelationships returns one page ordered by ID: those naming
	// hostID at either end, or all when it is empty.
	ListHostRelationships(ctx context.Context, workspaceID domain.WorkspaceID, hostID, after ID, limit int) ([]HostRelationship, error)
	DeleteHostRelationship(ctx context.Context, workspaceID domain.WorkspaceID, id ID) error
}
