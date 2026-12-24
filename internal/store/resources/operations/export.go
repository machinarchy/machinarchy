package operations

import (
	"context"
	"database/sql"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// SealedOperation holds what is encrypted before the transaction opens.
type SealedOperation = sealedOperation

// SealOperation encrypts an Operation's data before its transaction opens.
func (s *Store) SealOperation(ctx context.Context, operation *resource.Operation) (SealedOperation, error) {
	return s.sealOperation(ctx, operation)
}

// LockTargets keeps the targets of all the Operations as they are until tx
// ends. Call it once, before the first InsertOperation of tx.
func (s *Store) LockTargets(ctx context.Context, tx *sql.Tx, operations ...*resource.Operation) error {
	return s.lockTargets(ctx, tx, operations...)
}

// InsertOperation stores a sealed Operation in tx.
func (s *Store) InsertOperation(ctx context.Context, tx *sql.Tx, operation *resource.Operation, sealed SealedOperation) error {
	return s.insertOperation(ctx, tx, operation, sealed)
}

// QueueStandalone queues an agent command that belongs to no Operation.
func (s *Store) QueueStandalone(ctx context.Context, tx *sql.Tx, c resource.AgentCommand) error {
	return s.queueStandalone(ctx, tx, c)
}

// AgentQueued tells this process about a committed agent command.
func (s *Store) AgentQueued(agentID string) { s.agentQueued(agentID) }

// LockHostAgent reports whether agentID is the Host's current, unrevoked agent,
// and keeps it so until tx ends.
func (s *Store) LockHostAgent(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, hostID resource.ID, agentID string) (bool, error) {
	return s.lockBindingRows(ctx, tx, workspaceID, hostID, agentID, "")
}
