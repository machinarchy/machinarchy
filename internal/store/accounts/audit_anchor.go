package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ auditanchor.Store = (*Store)(nil)

// AuditHeads implements auditanchor.Store. It reads the ends of each chain by
// index and counts on from the last anchor, so its cost follows the events since
// then and not the length of the trail.
func (s *Store) AuditHeads(ctx context.Context) ([]auditanchor.Head, error) {
	workspaces, err := s.auditedWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	heads := make([]auditanchor.Head, 0, len(workspaces))
	for _, workspaceID := range workspaces {
		head, err := s.auditHead(ctx, workspaceID)
		if err != nil {
			return nil, fmt.Errorf("audit head of workspace %d: %w", workspaceID, err)
		}
		if head != nil {
			heads = append(heads, *head)
		}
	}
	return heads, nil
}

// auditedWorkspaces lists the workspaces with audit events. It steps from one
// to the next in the index; DISTINCT would read every event.
func (s *Store) auditedWorkspaces(ctx context.Context) ([]domain.WorkspaceID, error) {
	rows, err := s.db.QueryContext(ctx, `WITH RECURSIVE ws(id) AS (
			SELECT (SELECT workspace_id FROM audit_events ORDER BY workspace_id LIMIT 1)
			UNION ALL
			SELECT (SELECT workspace_id FROM audit_events WHERE workspace_id > ws.id ORDER BY workspace_id LIMIT 1) FROM ws WHERE ws.id IS NOT NULL)
		SELECT id FROM ws WHERE id IS NOT NULL ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list audited workspaces: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list audited workspaces") }()
	var ids []domain.WorkspaceID
	for rows.Next() {
		var id domain.WorkspaceID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan audited workspace: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list audited workspaces: %w", err)
	}
	return ids, nil
}

// auditHead reads one chain's head, or nil when it has no events any more. All
// of it is one snapshot: a prune between two reads would give a wrong count,
// which the next anchors would carry on.
func (s *Store) auditHead(ctx context.Context, workspaceID domain.WorkspaceID) (*auditanchor.Head, error) {
	var options *sql.TxOptions
	if s.dialect == sqldialect.PostgreSQL {
		options = &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	}
	tx, err := s.db.BeginTx(ctx, options)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "read audit head")
	head := auditanchor.Head{WorkspaceID: workspaceID}
	checkpoint, err := s.latestAuditCheckpoint(ctx, tx, workspaceID)
	if err != nil {
		return nil, err
	}
	if checkpoint != nil {
		head.CheckpointHash = checkpoint.LastHash
	}
	// Events the checkpoint covers are pruned, also while they wait for deletion.
	start := covered(checkpoint)
	err = tx.QueryRowContext(ctx, s.bind(`SELECT id, hash FROM audit_events WHERE workspace_id = ? AND id > ? ORDER BY id DESC LIMIT 1`),
		workspaceID, start).Scan(&head.EventID, &head.Hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read newest event: %w", err)
	}
	var first string
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT occurred_at FROM audit_events WHERE workspace_id = ? AND id > ? ORDER BY id LIMIT 1`),
		workspaceID, start).Scan(&first); err != nil {
		return nil, fmt.Errorf("read oldest event: %w", err)
	}
	if head.FirstEventAt, err = sqldialect.ParseTime(first); err != nil {
		return nil, err
	}
	counted, after, err := s.anchoredEvents(ctx, tx, workspaceID, start)
	if err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM audit_events WHERE workspace_id = ? AND id > ?`),
		workspaceID, after).Scan(&head.Events); err != nil {
		return nil, fmt.Errorf("count new events: %w", err)
	}
	head.Events += counted
	return &head, nil
}

// anchoredEvents returns how many retained events the last anchor counted, and
// the ID after which the rest are to be counted. Without an anchor to go by (none
// yet, one that is pruned, or one of another history, as after a restored backup)
// that is everything after start, the end of the pruned range.
func (s *Store) anchoredEvents(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, start int64) (events int, after int64, err error) {
	var anchored, prunedSince int
	var eventID int64
	// The join finds the anchored event itself, with the anchored hash. The sum
	// is what was pruned since: the anchor counted up to its own checkpoint.
	err = tx.QueryRowContext(ctx, s.bind(`SELECT a.event_id, a.events,
			(SELECT COALESCE(SUM(c.events_removed), 0) FROM audit_checkpoints c WHERE c.workspace_id = a.workspace_id
				AND c.last_event_id > COALESCE((SELECT MAX(p.last_event_id) FROM audit_checkpoints p
					WHERE p.workspace_id = a.workspace_id AND p.last_hash = a.checkpoint_hash), 0))
		FROM audit_anchors a JOIN audit_events e ON e.id = a.event_id AND e.workspace_id = a.workspace_id AND e.hash = a.hash
		WHERE a.workspace_id = ? AND a.event_id > ?`), workspaceID, start).Scan(&eventID, &anchored, &prunedSince)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, start, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("read last anchor: %w", err)
	}
	if anchored <= prunedSince {
		return 0, start, nil // the anchored event is retained, so it counted at least that
	}
	return anchored - prunedSince, eventID, nil
}

// LastAnchor implements auditanchor.Store.
func (s *Store) LastAnchor(ctx context.Context, workspaceID domain.WorkspaceID) (*auditanchor.Last, error) {
	var (
		last auditanchor.Last
		at   string
	)
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT event_id, hash, checkpoint_hash, anchor_hash, anchored_at
		FROM audit_anchors WHERE workspace_id = ?`), workspaceID).Scan(&last.EventID, &last.Hash, &last.CheckpointHash, &last.AnchorHash, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read audit anchor: %w", err)
	}
	if last.AnchoredAt, err = time.Parse(time.RFC3339Nano, at); err != nil {
		return nil, fmt.Errorf("read audit anchor time: %w", err)
	}
	return &last, nil
}

// SaveAnchor implements auditanchor.Store.
func (s *Store) SaveAnchor(ctx context.Context, record auditanchor.Record, at time.Time) error {
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO audit_anchors (workspace_id, event_id, hash, events, checkpoint_hash, anchor_hash, anchored_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (workspace_id) DO UPDATE SET event_id = excluded.event_id, hash = excluded.hash, events = excluded.events,
			checkpoint_hash = excluded.checkpoint_hash, anchor_hash = excluded.anchor_hash, anchored_at = excluded.anchored_at`),
		record.WorkspaceID, record.EventID, record.Hash, record.Events, record.CheckpointHash, record.AnchorHash, at.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("save audit anchor: %w", err)
	}
	return nil
}
