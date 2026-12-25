package resource

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Catalogs of agent-local convergence (vision F4, ADR-080 §2, agent ADR-0015).
// A catalog is the signed, short-lived desired state of one enforce assignment
// on one Host; the agent re-applies it on its own until it expires. The
// controller signs it, keeps the last one issued per assignment and Host, and
// re-signs it at about half its validity while the assignment still holds.

// ErrConfigCatalogNotFound: no catalog was issued for the assignment and Host.
var ErrConfigCatalogNotFound = errors.New("config catalog not found")

// CatalogDelivery is what became of the last command about a catalog.
type CatalogDelivery string

// Catalog delivery states. A catalog never sent has none.
const (
	CatalogInstalling CatalogDelivery = "installing"
	CatalogInstalled  CatalogDelivery = "installed"
	CatalogRefused    CatalogDelivery = "refused"
	CatalogRemoving   CatalogDelivery = "removing"
	CatalogRemoved    CatalogDelivery = "removed"
)

// CatalogUnanswered is the result code of an install the agent took but never
// answered, which is what an agent too old to know the command does.
const CatalogUnanswered = "unanswered"

// ConfigCatalog is the last catalog issued for one assignment on one Host.
type ConfigCatalog struct {
	WorkspaceID  domain.WorkspaceID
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

	// Delivery is the state of the last command, OperationID the one its
	// result carries. CommandExpiresAt ends its lifetime; CommandDelivered
	// says the agent acknowledged receiving it.
	Delivery         CatalogDelivery
	OperationID      string
	CommandExpiresAt time.Time
	CommandDelivered bool
	// ResultCode is why the agent refused, kept until another answer.
	ResultCode string
}

// NotConvergingLocally reports that the Host's agent does not run catalogs, so
// only the controller's own applies reach it.
func (c *ConfigCatalog) NotConvergingLocally() bool {
	return c.ResultCode == agentv1.CodeLocalConvergenceDisabled || c.ResultCode == CatalogUnanswered
}

// MaxLocalRunsPerHost is the number of local runs kept per assignment and Host.
const MaxLocalRunsPerHost = 20

// ConfigLocalRun is one run an agent made on its own from a catalog. It does
// not count as an enforcement attempt.
type ConfigLocalRun struct {
	AgentID     string
	OperationID string
	// CatalogID names the catalog the run is of; the store fills WorkspaceID,
	// AssignmentID and HostID from it.
	CatalogID       string
	WorkspaceID     domain.WorkspaceID
	AssignmentID    ID
	HostID          ID
	CatalogRevision int64
	Status          string
	Code            string
	Items           []ConfigLocalItem
	// DroppedResults counts earlier runs the agent discarded unreported.
	DroppedResults int
	// CatalogSuspended: after this run the agent stopped re-applying the catalog.
	CatalogSuspended bool
	CompletedAt      time.Time
	ReceivedAt       time.Time
}

// ConfigLocalItem is what a local run did to one item. It holds no changes or
// messages.
type ConfigLocalItem struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	ErrorClass string `json:"errorClass,omitempty"`
}

// ConfigCatalogRepository keeps the issued catalogs.
type ConfigCatalogRepository interface {
	// GetConfigCatalog returns ErrConfigCatalogNotFound when none was issued.
	GetConfigCatalog(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, hostID ID) (*ConfigCatalog, error)
	// GetConfigCatalogState is GetConfigCatalog without the Envelope, which can
	// be large and is needed only to send the catalog.
	GetConfigCatalogState(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, hostID ID) (*ConfigCatalog, error)
	// ListConfigCatalogs returns the catalogs of an assignment by Host, without
	// their Envelope.
	ListConfigCatalogs(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID ID) ([]ConfigCatalog, error)
	// SaveConfigCatalog stores the catalog; ErrConflict when a catalog of an
	// equal or higher revision is stored (another replica issued it first).
	// commands are queued for their agents, and the Config Policy decision
	// that allowed the catalog, if any, is stored in the same transaction.
	SaveConfigCatalog(ctx context.Context, catalog *ConfigCatalog, decision *ConfigPolicyDecision, commands ...AgentCommand) error
	// QueueConfigCatalogCommand queues another command about a stored catalog
	// and makes it the awaited one, in one transaction. ErrConflict when the
	// stored catalog is no longer as given.
	QueueConfigCatalogCommand(ctx context.Context, catalog *ConfigCatalog, delivery CatalogDelivery, command AgentCommand) error
	// RecordConfigCatalogResult stores an agent's answer to the awaited command
	// of a catalog. false means no catalog awaits that operation of that agent,
	// or the Host is no longer bound to it.
	RecordConfigCatalogResult(ctx context.Context, agentID, operationID string, succeeded bool, code string) (bool, error)
	// RecordConfigLocalRun stores a local run once. false means it was stored
	// before, the agent holds no such catalog at that revision or a later one,
	// or the Host is no longer bound to it.
	RecordConfigLocalRun(ctx context.Context, run *ConfigLocalRun) (bool, error)
	// ListLatestConfigLocalRuns returns the newest kept run of each Host of an
	// assignment, by Host. Its DroppedResults is the sum over all kept runs of
	// the Host.
	ListLatestConfigLocalRuns(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID ID) ([]ConfigLocalRun, error)
}
