package auditanchor

import (
	"context"
	"time"
)

// Head is the current end of one workspace's audit chain.
type Head struct {
	WorkspaceID    int
	EventID        int64
	Hash           string
	Events         int
	CheckpointHash string
}

// Last is the newest anchor acknowledged by the sink.
type Last struct {
	EventID        int64
	Hash           string
	CheckpointHash string
	AnchorHash     string
	AnchoredAt     time.Time
}

// Store is the database side of anchoring.
type Store interface {
	// AuditHeads lists the head of every workspace that has audit events.
	AuditHeads(ctx context.Context) ([]Head, error)
	// LastAnchor returns the newest saved anchor, or nil.
	LastAnchor(ctx context.Context, workspaceID int) (*Last, error)
	SaveAnchor(ctx context.Context, record Record, at time.Time) error
}
