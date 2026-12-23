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

// AuditHeads implements auditanchor.Store.
func (s *Store) AuditHeads(ctx context.Context) ([]auditanchor.Head, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT workspace_id, MAX(id), COUNT(*), MIN(occurred_at) FROM audit_events GROUP BY workspace_id ORDER BY workspace_id`)
	if err != nil {
		return nil, fmt.Errorf("list audit heads: %w", err)
	}
	var heads []auditanchor.Head
	for rows.Next() {
		var h auditanchor.Head
		var first string
		if err := rows.Scan(&h.WorkspaceID, &h.EventID, &h.Events, &first); err != nil {
			_ = rows.Close() //nolint:sqlclosecheck // closed early: the next statement needs the connection
			return nil, fmt.Errorf("scan audit head: %w", err)
		}
		var err error
		if h.FirstEventAt, err = sqldialect.ParseTime(first); err != nil {
			_ = rows.Close() //nolint:sqlclosecheck // closed early: the next statement needs the connection
			return nil, fmt.Errorf("audit head: %w", err)
		}
		heads = append(heads, h)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("list audit heads: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range heads {
		if err := s.db.QueryRowContext(ctx, s.bind(`SELECT hash FROM audit_events WHERE id = ?`), heads[i].EventID).Scan(&heads[i].Hash); err != nil {
			return nil, fmt.Errorf("read audit head hash: %w", err)
		}
		cp, err := s.latestAuditCheckpoint(ctx, s.db, heads[i].WorkspaceID)
		if err != nil {
			return nil, err
		}
		if cp != nil {
			heads[i].CheckpointHash = cp.LastHash
		}
	}
	return heads, nil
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
