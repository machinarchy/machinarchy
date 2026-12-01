// Package anchorcheck verifies audit anchor records (ADR-063) against an audit
// trail fetched through the public API. It deliberately shares no code with
// the server (ADR-035): the record format is a contract, and a test in
// internal/auditanchor checks both sides agree.
package anchorcheck

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Record is one anchor: the head of a workspace's audit chain at a time,
// linked to the previous anchor of that workspace.
type Record struct {
	WorkspaceID    int    `json:"workspaceId"`
	EventID        int64  `json:"eventId"`
	Hash           string `json:"hash"`
	Events         int    `json:"events"`
	CheckpointHash string `json:"checkpointHash,omitempty"`
	CreatedAt      string `json:"createdAt"`
	PrevAnchorHash string `json:"prevAnchorHash,omitempty"`
	AnchorHash     string `json:"anchorHash"`
}

// ComputeHash returns the SHA-256 over every field except AnchorHash.
func (r Record) ComputeHash() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("audit-anchor-v1|%d|%d|%s|%d|%s|%s|%s",
		r.WorkspaceID, r.EventID, r.Hash, r.Events, r.CheckpointHash, r.CreatedAt, r.PrevAnchorHash)))
	return hex.EncodeToString(sum[:])
}

// Parse reads JSON-lines anchors, skipping blank lines.
func Parse(reader io.Reader) ([]Record, error) {
	var records []Record
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		if text == "" {
			continue
		}
		var r Record
		if err := json.Unmarshal([]byte(text), &r); err != nil {
			return nil, fmt.Errorf("anchor line %d: %w", line, err)
		}
		records = append(records, r)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read anchors: %w", err)
	}
	return records, nil
}

// Chain is what the server's audit trail holds, as the client saw it.
type Chain struct {
	// Hashes maps retained event IDs to their hashes.
	Hashes map[int64]string
	// Head is the newest event ID.
	Head int64
	// CheckpointID and CheckpointHash describe the newest prune checkpoint (0 if none).
	CheckpointID   int64
	CheckpointHash string
}

// Result is the outcome of checking anchors against a chain.
type Result struct {
	Checked  int
	Covered  int // anchors older than the checkpoint: kept as evidence, not re-checkable
	Problems []string
}

// OK reports whether no problem was found.
func (r Result) OK() bool { return len(r.Problems) == 0 }

// Verify checks the anchors of one workspace: each record's own hash, that
// the records chain, and that every anchored event still exists in chain with
// the anchored hash. An anchored event beyond the head means the tail was cut.
func Verify(workspaceID int, records []Record, chain Chain) Result {
	var result Result
	seen := map[string]bool{"": true}
	for i, r := range records {
		if r.WorkspaceID != workspaceID {
			continue
		}
		result.Checked++
		label := fmt.Sprintf("anchor %d (event %d)", i+1, r.EventID)
		if r.AnchorHash != r.ComputeHash() {
			result.Problems = append(result.Problems, label+": the record was altered (its hash does not match)")
		}
		if !seen[r.PrevAnchorHash] {
			result.Problems = append(result.Problems, label+": the previous anchor is missing from the sink (records were removed)")
		}
		seen[r.AnchorHash] = true
		switch hash, ok := chain.Hashes[r.EventID]; {
		case ok && hash != r.Hash:
			result.Problems = append(result.Problems, label+": the event's hash differs from the anchored hash (history was rewritten)")
		case ok:
		case r.EventID > chain.Head:
			result.Problems = append(result.Problems, label+": the anchored event is newer than the server's head (the tail was removed)")
		case r.EventID == chain.CheckpointID && chain.CheckpointID != 0:
			if r.Hash != chain.CheckpointHash {
				result.Problems = append(result.Problems, label+": the checkpoint hash differs from the anchored hash")
			}
		case r.EventID < chain.CheckpointID:
			result.Covered++
		default:
			result.Problems = append(result.Problems, label+": the anchored event is missing from the server's trail")
		}
	}
	return result
}
