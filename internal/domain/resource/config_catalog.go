package resource

import (
	"context"
	"errors"
	"time"
)

// Catalogs of agent-local convergence (vision F4, ADR-080 §2, agent ADR-0015).
// A catalog is the signed, short-lived desired state of one enforce assignment
// on one Host; the agent re-applies it on its own until it expires. The
// controller signs it, keeps the last one issued per assignment and Host, and
// re-signs it at about half its validity while the assignment still holds.

// ErrConfigCatalogNotFound: no catalog was issued for the assignment and Host.
var ErrConfigCatalogNotFound = errors.New("config catalog not found")

// ConfigCatalog is the last catalog issued for one assignment on one Host.
type ConfigCatalog struct {
	WorkspaceID  int
	AssignmentID ID
	HostID       ID
	// CatalogID names this assignment on this Host; it is stable across revisions.
	CatalogID string
	AgentID   string
	// AssignmentVersion is the resource version the catalog was made from.
	AssignmentVersion uint64
	// Revision grows with every issue, so an agent accepts a re-signed catalog.
	Revision        int64
	IssuedAt        time.Time
	ExpiresAt       time.Time
	IntervalSeconds int
	// ExcludedItems are the items left out because they refer to a secret, or
	// require one that does.
	ExcludedItems []string
	// Envelope is the signed catalog as the agent receives it.
	Envelope []byte
}

// ConfigCatalogRepository keeps the issued catalogs.
type ConfigCatalogRepository interface {
	// GetConfigCatalog returns ErrConfigCatalogNotFound when none was issued.
	GetConfigCatalog(ctx context.Context, workspaceID int, assignmentID, hostID ID) (*ConfigCatalog, error)
	ListConfigCatalogs(ctx context.Context, workspaceID int, assignmentID ID) ([]ConfigCatalog, error)
	// SaveConfigCatalog stores the catalog; ErrConflict when a catalog of an
	// equal or higher revision is stored (another replica issued it first).
	SaveConfigCatalog(ctx context.Context, catalog *ConfigCatalog) error
}
