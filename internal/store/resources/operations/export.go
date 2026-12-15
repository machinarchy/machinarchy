package operations

import (
	"context"
	"database/sql"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// SealedOperation holds what is encrypted before the transaction opens.
type SealedOperation = sealedOperation

// SealOperation encrypts an Operation's data before its transaction opens.
func (s *Store) SealOperation(ctx context.Context, operation *resource.Operation) (SealedOperation, error) {
	return s.sealOperation(ctx, operation)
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

// Changed runs an agent command update and reports whether a row changed.
func (s *Store) Changed(ctx context.Context, query string, args ...any) (bool, error) {
	return s.changed(ctx, query, args...)
}
