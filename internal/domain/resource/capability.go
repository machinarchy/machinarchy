package resource

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Agent commands for capability Operations (ADR-057, ADR-082). Each target of
// a capability Operation gets one request command, written in the same
// transaction that marks the target Running; cancellation adds a cancel
// command, and a stored result adds an acknowledgement. The rows are the
// source of truth of both delivery engines: the gateway reads a row, records
// the send and signs the command when it delivers it.

// AgentCommandType is the command sent to the agent.
type AgentCommandType string

// Command types (agentv1 command types).
const (
	AgentCommandRequest AgentCommandType = "operation.request"
	AgentCommandCancel  AgentCommandType = "operation.cancel"
	// AgentCommandResultAck acknowledges a stored terminal result. It has no
	// Operation or Host reference.
	AgentCommandResultAck AgentCommandType = "result.ack"
	// AgentCommandCatalogInstall and AgentCommandCatalogRemove give an agent a
	// catalog and take it back (see ConfigCatalog).
	AgentCommandCatalogInstall AgentCommandType = "catalog.install"
	AgentCommandCatalogRemove  AgentCommandType = "catalog.remove"
)

// Standalone reports whether the command belongs to no Operation: it is queued
// beside the acknowledgements and its row is deleted once delivered or given up.
func (t AgentCommandType) Standalone() bool {
	return t != AgentCommandRequest && t != AgentCommandCancel
}

// AgentCommandState is where a command is on its way to the agent.
type AgentCommandState string

// Command states.
const (
	AgentCommandPending   AgentCommandState = "pending"
	AgentCommandPublished AgentCommandState = "published"
	// AgentCommandDelivered: the agent acknowledged it.
	AgentCommandDelivered AgentCommandState = "delivered"
	// AgentCommandExpired: its lifetime ended without an acknowledgement.
	AgentCommandExpired AgentCommandState = "expired"
	// AgentCommandUndeliverable: sent MaxAgentSends times without one.
	AgentCommandUndeliverable AgentCommandState = "undeliverable"
)

// Delivery limits (ADR-082).
const (
	// MaxAgentSends is how often a command is sent to an agent before it is
	// undeliverable and no longer holds back the agent's queue.
	MaxAgentSends = 5
	// AgentAckTimeout is how long a send may stay unacknowledged.
	AgentAckTimeout = 30 * time.Second
)

// AgentCommand is one durable command to an agent.
type AgentCommand struct {
	CommandID   string
	OperationID ID
	HostID      ID
	WorkspaceID domain.WorkspaceID
	AgentID     string
	// BindingEpoch is the creation time of the host binding the command was
	// issued under (ADR-069 section 2), compared for equality only. Zero
	// means no epoch: the command is not checked.
	BindingEpoch int64
	// AgentOperationID is the agent's ID for this target's call; results
	// carry it.
	AgentOperationID string
	Type             AgentCommandType
	// Input is what a catalog command carries; other commands have none here.
	Input         []byte
	State         AgentCommandState
	Attempts      int
	NextAttemptAt time.Time
	CreatedAt     time.Time
	ExpiresAt     time.Time
	// ResultDueAt: a request target with no terminal result by then is Lost.
	ResultDueAt time.Time
	PublishedAt time.Time
	// Sends counts the sends to the agent's stream; zero means the agent
	// cannot have the command. SentAt is the last one.
	Sends  int
	SentAt time.Time
}

// AgentQueueStats describes the commands of one kind that are not delivered.
type AgentQueueStats struct {
	Queued int
	// Oldest is the age of the oldest of them whose agent holds a live lease.
	Oldest time.Duration
}

// ErrAgentCommandNotFound reports an unknown agent operation or command.
var ErrAgentCommandNotFound = errors.New("agent command not found")

// CapabilityRepository persists agent commands and capability targets.
type CapabilityRepository interface {
	// DispatchCapabilityTarget records the request command and moves the
	// Pending target to Running with attempt 1 and no lease, in one
	// transaction, while the Operation is Running. ErrOperationFinished
	// otherwise.
	DispatchCapabilityTarget(ctx context.Context, command AgentCommand) error
	// AddCancelCommands records a cancel command for every Running target
	// of a capability Operation that has a request command. It is created
	// after that request and expires after it, whatever now is.
	AddCancelCommands(ctx context.Context, workspaceID domain.WorkspaceID, operationID ID, now time.Time, lifetime time.Duration) (int, error)
	// ListUnsettledAgentCommands returns undelivered commands that must not
	// be delivered any more: expired, sent MaxAgentSends times with the last
	// send unacknowledged for AgentAckTimeout, or a request or catalog.install
	// for which BindingCurrent is false.
	ListUnsettledAgentCommands(ctx context.Context, now time.Time, limit int) ([]AgentCommand, error)
	// SettleAgentCommand moves such a command to state (an acknowledgement
	// row is deleted). false means it was delivered or sent again meanwhile.
	SettleAgentCommand(ctx context.Context, command AgentCommand, state AgentCommandState) (bool, error)
	// GetAgentRequest returns the request command for an agent operation ID.
	GetAgentRequest(ctx context.Context, agentOperationID string) (AgentCommand, error)
	// ListOverdueCapabilityTargets returns request commands whose target is
	// still Running after its ResultDueAt.
	ListOverdueCapabilityTargets(ctx context.Context, now time.Time, limit int) ([]AgentCommand, error)
	// BindingCurrent reports whether the command's host binding is still the
	// host's current one and its agent is not revoked. A catalog.install is
	// current while its catalog awaits it and the host is bound to its agent.
	// Any other command without an epoch is always current.
	BindingCurrent(ctx context.Context, command AgentCommand) (bool, error)
	// StoreAgentResult stores an agent's result for the command's target,
	// with the host facts or package inventory it reported if any, in one
	// transaction with the binding check. When the binding is no longer current, no output or
	// facts or inventory are stored, the target becomes Interrupted with
	// ErrorClassStaleAssignment and stale is true. ErrOperationFinished
	// means the target was already final.
	StoreAgentResult(ctx context.Context, cmd StoreAgentResultCommand) (stale bool, err error)
}

// AgentDeliveryRepository is what the gateway and the delivery engines need
// of the command rows (ADR-082). Commands and acknowledgements form one queue
// per agent, ordered by creation time; ClaimNextAgentCommand takes cancels
// first.
type AgentDeliveryRepository interface {
	// GetQueuedAgentCommand returns agentID's undelivered command or
	// acknowledgement id, or ErrAgentCommandNotFound.
	GetQueuedAgentCommand(ctx context.Context, agentID, id string) (AgentCommand, error)
	// GetAgentCommand returns agentID's request command in any state, or
	// ErrAgentCommandNotFound.
	GetAgentCommand(ctx context.Context, agentID, commandID string) (AgentCommand, error)
	// RecordAgentSend counts a send about to happen. false means the command
	// must not be sent: delivered, settled, expired or out of sends.
	RecordAgentSend(ctx context.Context, command AgentCommand, now time.Time) (bool, error)
	// MarkAgentCommandDelivered records the agent's acknowledgement; an
	// acknowledgement row is deleted.
	MarkAgentCommandDelivered(ctx context.Context, command AgentCommand, now time.Time) error
	// BindingCurrent is CapabilityRepository.BindingCurrent.
	BindingCurrent(ctx context.Context, command AgentCommand) (bool, error)
	// GetOperation returns the Operation whose task a request command runs.
	GetOperation(ctx context.Context, workspaceID domain.WorkspaceID, id ID) (*Operation, error)
	// AddResultAck queues an acknowledgement.
	AddResultAck(ctx context.Context, ack AgentCommand) error

	// ClaimNextAgentCommand claims, for replica until until, agentID's next
	// pending, unexpired command: a cancel whose own request is no longer
	// pending, the one with the fewest sends first, else the oldest command.
	// ok is false when there is none or any command of the agent is claimed.
	ClaimNextAgentCommand(ctx context.Context, agentID, replica string, now, until time.Time) (id string, ok bool, err error)
	// ReleaseAgentClaim gives up replica's claim on id.
	ReleaseAgentClaim(ctx context.Context, id, replica string) error
	// AgentsWithQueuedCommands returns which of agentIDs have a pending,
	// unexpired command, in one query.
	AgentsWithQueuedCommands(ctx context.Context, agentIDs []string, now time.Time) ([]string, error)
	// OnAgentCommandQueued installs the function called, after the commit,
	// for every command this process queues.
	OnAgentCommandQueued(func(agentID string))

	// ListDueAgentCommands returns pending commands due for publishing, without
	// what they carry: only their IDs are published.
	ListDueAgentCommands(ctx context.Context, now time.Time, limit int) ([]AgentCommand, error)
	// MarkAgentCommandPublished records the broker's confirmation.
	MarkAgentCommandPublished(ctx context.Context, command AgentCommand, now time.Time) error
	// RetryAgentCommand counts a failed publish and sets the next attempt.
	RetryAgentCommand(ctx context.Context, command AgentCommand, next time.Time) error

	// AgentQueueStats reports the undelivered rows, by commands and
	// acknowledgements.
	AgentQueueStats(ctx context.Context, now time.Time) (commands, acks AgentQueueStats, err error)

	// RegisterDeliveryReplica records or refreshes replica's engine. It
	// returns ErrDeliveryEngineMismatch while another replica seen since
	// liveSince records another engine.
	RegisterDeliveryReplica(ctx context.Context, replica, engine string, now, liveSince time.Time) error
	// RemoveDeliveryReplica forgets a replica that is stopping.
	RemoveDeliveryReplica(ctx context.Context, replica string) error
}

// ErrDeliveryEngineMismatch reports that a running control manager uses
// another delivery engine.
var ErrDeliveryEngineMismatch = errors.New("another control manager uses a different agent delivery engine")
