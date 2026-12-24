package configs

import (
	"context"
	"database/sql"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	opstore "github.com/machinarchy/machinarchy/internal/store/resources/operations"
)

type sealedOperation = opstore.SealedOperation

func (s *Store) sealOperation(ctx context.Context, operation *resource.Operation) (sealedOperation, error) {
	return s.ops.SealOperation(ctx, operation)
}

func (s *Store) lockTargets(ctx context.Context, tx *sql.Tx, operations []*resource.Operation) error {
	return s.ops.LockTargets(ctx, tx, operations...)
}

func (s *Store) insertOperation(ctx context.Context, tx *sql.Tx, operation *resource.Operation, sealed sealedOperation) error {
	return s.ops.InsertOperation(ctx, tx, operation, sealed)
}

func (s *Store) queueStandalone(ctx context.Context, tx *sql.Tx, c resource.AgentCommand) error {
	return s.ops.QueueStandalone(ctx, tx, c)
}

func (s *Store) agentQueued(agentID string) { s.ops.AgentQueued(agentID) }

func (s *Store) lockHostAgent(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, hostID resource.ID, agentID string) (bool, error) {
	return s.ops.LockHostAgent(ctx, tx, workspaceID, hostID, agentID)
}
