// Package auditanchor sends audit chain head hashes to storage outside the
// application database (ADR-063, ADR-040). A record holds hashes and counters
// only, never event details.
package auditanchor

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Record is one anchor: the head of a workspace's audit chain at a time,
// linked to the previous anchor of that workspace.
type Record struct {
	WorkspaceID    domain.WorkspaceID `json:"workspaceId"`
	EventID        int64              `json:"eventId"`
	Hash           string             `json:"hash"`
	Events         int                `json:"events"`
	CheckpointHash string             `json:"checkpointHash,omitempty"`
	CreatedAt      string             `json:"createdAt"`
	PrevAnchorHash string             `json:"prevAnchorHash,omitempty"`
	AnchorHash     string             `json:"anchorHash"`
}

// ComputeHash returns the SHA-256 over every field except AnchorHash.
func (r Record) ComputeHash() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("audit-anchor-v1|%d|%d|%s|%d|%s|%s|%s",
		r.WorkspaceID, r.EventID, r.Hash, r.Events, r.CheckpointHash, r.CreatedAt, r.PrevAnchorHash)))
	return hex.EncodeToString(sum[:])
}

// NewRecord builds a sealed record.
func NewRecord(workspaceID domain.WorkspaceID, eventID int64, hash string, events int, checkpointHash, prev string, at time.Time) Record {
	r := Record{WorkspaceID: workspaceID, EventID: eventID, Hash: hash, Events: events, CheckpointHash: checkpointHash,
		CreatedAt: at.UTC().Format(time.RFC3339Nano), PrevAnchorHash: prev}
	r.AnchorHash = r.ComputeHash()
	return r
}
