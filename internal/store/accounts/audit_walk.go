package accounts

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// auditPageSize is how many events one statement reads or deletes.
const auditPageSize = 1000

// auditWalk is one check of a chain, from the newest prune checkpoint on.
type auditWalk struct {
	checkpoint *domain.AuditCheckpoint
	result     domain.AuditVerification
	// last is the newest event that was read and is intact.
	last domain.StoredAuditEvent
}

// covered is the newest event ID the checkpoint stands for, 0 without one.
// Events up to it are pruned, also those that are still to be deleted.
func covered(checkpoint *domain.AuditCheckpoint) int64 {
	if checkpoint == nil {
		return 0
	}
	return checkpoint.LastEventID
}

// walkAudit checks the chain of the events below before, or all when it is 0.
// It holds no lock and no transaction, so audited work goes on. A prune that
// ends meanwhile removes events the walk has still to read; that is no broken
// chain, and the walk starts over from the new checkpoint.
func (s *Store) walkAudit(ctx context.Context, workspaceID domain.WorkspaceID, before int64) (*auditWalk, error) {
	checkpoint, err := s.latestAuditCheckpoint(ctx, s.db, workspaceID)
	if err != nil {
		return nil, err
	}
	for {
		walk, err := s.walkAuditFrom(ctx, workspaceID, checkpoint, before)
		if err != nil {
			return nil, err
		}
		newest, err := s.latestAuditCheckpoint(ctx, s.db, workspaceID)
		if err != nil {
			return nil, err
		}
		if walk.result.Valid || covered(newest) == covered(checkpoint) {
			return walk, nil
		}
		checkpoint = newest
	}
}

func (s *Store) walkAuditFrom(ctx context.Context, workspaceID domain.WorkspaceID, checkpoint *domain.AuditCheckpoint, before int64) (*auditWalk, error) {
	walk := &auditWalk{checkpoint: checkpoint}
	verifier := domain.NewAuditChainVerifier()
	if checkpoint != nil {
		verifier = domain.NewAuditChainVerifierFrom(checkpoint.LastHash)
	}
	after := covered(checkpoint)
	for {
		page, err := s.auditPage(ctx, workspaceID, after, before)
		if err != nil {
			return nil, err
		}
		for _, stored := range page {
			if !verifier.Add(stored) {
				walk.result = verifier.Result()
				return walk, nil
			}
			walk.last = stored
		}
		if len(page) < auditPageSize {
			walk.result = verifier.Result()
			return walk, nil
		}
		after = walk.last.ID
	}
}

// auditPage reads the next events after an ID, oldest first, and below before
// unless it is 0.
func (s *Store) auditPage(ctx context.Context, workspaceID domain.WorkspaceID, after, before int64) ([]domain.StoredAuditEvent, error) {
	query, args := `SELECT `+auditColumns+` FROM audit_events WHERE workspace_id = ? AND id > ?`, []any{workspaceID, after}
	if before > 0 {
		query, args = query+` AND id < ?`, append(args, before)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+` ORDER BY id LIMIT ?`), append(args, auditPageSize)...)
	if err != nil {
		return nil, fmt.Errorf("read audit events to check: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "check audit chain") }()
	var page []domain.StoredAuditEvent
	for rows.Next() {
		stored, err := scanAuditEvent(rows)
		if err != nil {
			return nil, err
		}
		page = append(page, stored)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit events: %w", err)
	}
	return page, nil
}
