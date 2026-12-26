package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

var _ domain.PrunedAuditRemover = (*Store)(nil)

// rowQuerier is the read side shared by *sql.DB and *sql.Tx.
type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// latestAuditCheckpoint returns the workspace's newest prune checkpoint, or nil
// when nothing was ever pruned.
func (s *Store) latestAuditCheckpoint(ctx context.Context, q rowQuerier, workspaceID domain.WorkspaceID) (*domain.AuditCheckpoint, error) {
	var (
		cp      domain.AuditCheckpoint
		created string
	)
	err := q.QueryRowContext(ctx, s.bind(`SELECT id, last_event_id, last_hash, events_removed, actor_user_id, created_at
		FROM audit_checkpoints WHERE workspace_id = ? ORDER BY last_event_id DESC LIMIT 1`), workspaceID).
		Scan(&cp.ID, &cp.LastEventID, &cp.LastHash, &cp.EventsRemoved, &cp.ActorUserID, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read audit checkpoint: %w", err)
	}
	if parsed, perr := time.Parse(time.RFC3339Nano, created); perr == nil {
		cp.CreatedAt = parsed
	}
	return &cp, nil
}

// PruneAudit removes the workspace's events with an ID below req.BeforeID and
// leaves a checkpoint (ADR-061). It first checks the range it would remove, from
// the previous checkpoint on, and refuses unless the chain is intact there, the
// newest event is older than domain.MinAuditPruneAge, and the caller's archive
// hash and count match what is about to go. The events cannot change after that
// check: the database refuses it.
//
// The checkpoint and the audit.pruned event commit together, under the lock of
// the chain. From then on the chain starts after the checkpoint, so the events
// below it are deleted in parts and without the lock. What a stop leaves is
// deleted later by RemovePrunedAuditEvents.
func (s *Store) PruneAudit(ctx context.Context, workspaceID domain.WorkspaceID, req domain.AuditPruneRequest, now time.Time) (*domain.AuditCheckpoint, error) {
	if workspaceID <= 0 {
		return nil, fmt.Errorf("%w: a workspace is required", domain.ErrInvalidInput)
	}
	if err := domain.ValidateAuditPrune(req); err != nil {
		return nil, err
	}
	walk, err := s.walkAudit(ctx, workspaceID, req.BeforeID)
	if err != nil {
		return nil, err
	}
	if err := checkPrune(walk, req, now); err != nil {
		return nil, err
	}
	checkpoint, err := s.saveCheckpoint(ctx, workspaceID, walk, now)
	if err != nil {
		return nil, err
	}
	// The prune is decided and recorded, so a failure here is not the caller's.
	for {
		n, err := s.deletePruned(ctx, workspaceID, checkpoint.LastEventID, auditPageSize)
		if err != nil {
			s.logger.Warn("pruned audit events are still to be deleted; the hourly clean-up goes on", "workspace_id", workspaceID, "error", err)
			return checkpoint, nil
		}
		if n < auditPageSize {
			return checkpoint, nil
		}
	}
}

// checkPrune refuses a prune of what walk read, unless it is intact, old enough
// and what the caller archived.
func checkPrune(walk *auditWalk, req domain.AuditPruneRequest, now time.Time) error {
	last, count := walk.last, walk.result.Events
	switch {
	case !walk.result.Valid:
		return fmt.Errorf("%w: the audit chain is broken at event %d, so nothing was pruned (run audit verify)",
			domain.ErrInvalidInput, walk.result.FirstInvalidID)
	case count == 0:
		return fmt.Errorf("%w: there are no events below %d to prune", domain.ErrInvalidInput, req.BeforeID)
	case last.OccurredAt.IsZero() || last.OccurredAt.After(now.Add(-domain.MinAuditPruneAge)):
		return fmt.Errorf("%w: the newest event to prune (%d) is younger than %d days", domain.ErrInvalidInput,
			last.ID, int(domain.MinAuditPruneAge/(24*time.Hour)))
	case count != req.ArchiveCount || last.Hash != req.ArchiveHeadHash:
		return fmt.Errorf("%w: the server would remove %d events ending at event %d with hash %s",
			domain.ErrAuditArchiveMismatch, count, last.ID, last.Hash)
	}
	return nil
}

// saveCheckpoint records the prune of what walk read, unless another prune was
// recorded since the walk began.
func (s *Store) saveCheckpoint(ctx context.Context, workspaceID domain.WorkspaceID, walk *auditWalk, now time.Time) (*domain.AuditCheckpoint, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin audit prune transaction: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "prune audit")
	if s.dialect == sqldialect.PostgreSQL {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, auditLockClass, workspaceID); err != nil {
			return nil, fmt.Errorf("lock audit chain: %w", err)
		}
	}
	newest, err := s.latestAuditCheckpoint(ctx, tx, workspaceID)
	if err != nil {
		return nil, err
	}
	if covered(newest) != covered(walk.checkpoint) {
		return nil, fmt.Errorf("%w: another prune ended at event %d meanwhile, so nothing was pruned",
			domain.ErrAuditArchiveMismatch, covered(newest))
	}
	last, count := walk.last, walk.result.Events
	actorID := 0
	if actor, ok := domain.AuditActorFrom(ctx); ok {
		actorID = actor.UserID
	}
	checkpoint := domain.AuditCheckpoint{LastEventID: last.ID, LastHash: last.Hash, EventsRemoved: count, ActorUserID: actorID, CreatedAt: now.UTC()}
	if err := tx.QueryRowContext(ctx, s.bind(`INSERT INTO audit_checkpoints
		(workspace_id, last_event_id, last_hash, events_removed, actor_user_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?) RETURNING id`),
		workspaceID, last.ID, last.Hash, count, actorID, sqldialect.Time(now)).Scan(&checkpoint.ID); err != nil {
		return nil, fmt.Errorf("record audit checkpoint: %w", err)
	}
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{
		WorkspaceID: workspaceID, Action: domain.AuditPruned, TargetType: domain.AuditTargetTrail,
		TargetID: fmt.Sprint(last.ID),
		Details:  map[string]string{"removed": fmt.Sprint(count), "last_event_id": fmt.Sprint(last.ID), "last_hash": last.Hash},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit audit prune: %w", err)
	}
	return &checkpoint, nil
}

// deletePruned deletes up to limit events up to lastID, the oldest first. The
// delete trigger permits that only at or below a checkpoint of the workspace.
// Rows another deleter holds are passed over, so two of them do not deadlock.
func (s *Store) deletePruned(ctx context.Context, workspaceID domain.WorkspaceID, lastID int64, limit int) (int, error) {
	pruned := `SELECT id FROM audit_events WHERE workspace_id = ? AND id <= ? ORDER BY id LIMIT ?`
	if s.dialect == sqldialect.PostgreSQL {
		pruned += ` FOR UPDATE SKIP LOCKED`
	}
	n, err := txn.Delete(ctx, s.db, s.dialect, s.logger, "delete pruned audit events", `DELETE FROM audit_events WHERE id IN (`+pruned+`)`, workspaceID, lastID, limit)
	return int(n), err
}

// RemovePrunedAuditEvents implements domain.PrunedAuditRemover.
func (s *Store) RemovePrunedAuditEvents(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("%w: prune limit must be positive", domain.ErrInvalidInput)
	}
	total := 0
	for total < limit {
		var workspaceID domain.WorkspaceID
		var lastID int64
		err := txn.Run(txn.CleanUp(ctx, s.dialect), s.db, s.logger, "search for pruned audit events", func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT workspace_id, last_event_id FROM (
				SELECT workspace_id, MAX(last_event_id) AS last_event_id FROM audit_checkpoints GROUP BY workspace_id) AS c
			WHERE EXISTS (SELECT 1 FROM audit_events e WHERE e.workspace_id = c.workspace_id AND e.id <= c.last_event_id)
			ORDER BY workspace_id LIMIT 1`).Scan(&workspaceID, &lastID)
		})
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return total, fmt.Errorf("find pruned audit events: %w", err)
		}
		n, err := s.deletePruned(ctx, workspaceID, lastID, limit-total)
		if err != nil {
			return total, err
		}
		if n == 0 {
			break // another deleter holds the rest
		}
		total += n
	}
	return total, nil
}
