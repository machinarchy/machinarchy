package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// growAudit appends n intact events to workspace 1's chain, old enough to
// prune, and returns the whole trail, oldest first.
func growAudit(t *testing.T, f *fixture, n int) []domain.AuditEvent {
	t.Helper()
	ctx := context.Background()
	tx, err := f.stores.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	prev := domain.AuditGenesisHash
	if err := tx.QueryRowContext(ctx, `SELECT hash FROM audit_events WHERE workspace_id = 1 ORDER BY id DESC LIMIT 1`).Scan(&prev); err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	insert, err := tx.PrepareContext(ctx, f.pick(`INSERT INTO audit_events (workspace_id, occurred_at, action, target_type, target_id, outcome, details, prev_hash, hash) VALUES (1, ?, 'x', 'x', ?, 'success', '{}', ?, ?)`,
		`INSERT INTO audit_events (workspace_id, occurred_at, action, target_type, target_id, outcome, details, prev_hash, hash) VALUES (1, $1, 'x', 'x', $2, 'success', '{}', $3, $4)`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = insert.Close() }()
	at := sqldialect.Time(time.Now().Add(-domain.MinAuditPruneAge - time.Hour))
	for i := range n {
		event := domain.AuditEvent{WorkspaceID: 1, Action: "x", TargetType: "x", TargetID: fmt.Sprint(i), Outcome: "success", Details: map[string]string{}}
		hash := domain.ComputeAuditHash(prev, at, event)
		if _, err := insert.ExecContext(ctx, at, event.TargetID, prev, hash); err != nil {
			t.Fatal(err)
		}
		prev = hash
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return allAuditEvents(t, f)
}

// allAuditEvents reads the IDs and hashes of every stored event of workspace 1.
func allAuditEvents(t *testing.T, f *fixture) []domain.AuditEvent {
	t.Helper()
	rows, err := f.stores.DB.Query(`SELECT id, hash, action FROM audit_events WHERE workspace_id = 1 ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var events []domain.AuditEvent
	for rows.Next() {
		var event domain.AuditEvent
		if err := rows.Scan(&event.ID, &event.Hash, &event.Action); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

// onlyHead returns the head of workspace 1, the only one with events.
func onlyHead(t *testing.T, f *fixture) auditanchor.Head {
	t.Helper()
	heads, err := f.stores.AuditAnchors.AuditHeads(context.Background())
	if err != nil || len(heads) != 1 {
		t.Fatalf("AuditHeads() = %+v, %v; want one", heads, err)
	}
	return heads[0]
}

func saveAnchor(t *testing.T, f *fixture, head auditanchor.Head) {
	t.Helper()
	at := time.Now()
	if err := f.stores.AuditAnchors.SaveAnchor(context.Background(),
		auditanchor.NewRecord(1, head.EventID, head.Hash, head.Events, head.CheckpointHash, "", at), at); err != nil {
		t.Fatal(err)
	}
}

// testAuditPruneLetsWorkGoOn: events are audited while a prune checks the chain
// and between the parts it deletes (145.28).
func testAuditPruneLetsWorkGoOn(t *testing.T, f *fixture) {
	ctx := context.Background()
	user := f.member(t, "carol", domain.RoleOwner)
	pruner, log := f.recorded(t)
	events := growAudit(t, f, 2500)
	tokens, reads, deletes := 0, 0, 0
	log.before(func(query string) {
		switch {
		case strings.Contains(query, "actor_token_id") && strings.HasPrefix(query, "SELECT id"):
			reads++
		case strings.HasPrefix(query, "DELETE FROM audit_events"):
			deletes++
		default:
			return
		}
		limited, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		tokens++
		if err := f.stores.Access.CreateAPIToken(limited, seedToken(user.ID, tokens)); err != nil {
			t.Errorf("audited work during %.40q: %v", query, err)
		}
	})
	checkpoint, err := pruner.PruneAudit(ctx, 1, pruneRequest(events, 2399), oldEnough())
	log.before(nil)
	if err != nil {
		t.Fatal(err)
	}
	if reads < 3 || deletes < 3 {
		t.Errorf("read in %d parts and deleted in %d, want at least 3 each", reads, deletes)
	}
	if left := allAuditEvents(t, f); left[0].ID != events[2400].ID || checkpoint.EventsRemoved != 2400 {
		t.Errorf("oldest event = %d, %d removed; want %d, 2400", left[0].ID, checkpoint.EventsRemoved, events[2400].ID)
	}
	if got := mustVerify(t, f); !got.Valid || got.Events != len(events)-2400+tokens+1 {
		t.Errorf("verification = %+v, want %d intact events", got, len(events)-2400+tokens+1)
	}
}

// testAuditPruneStopped: a prune that stops while it deletes leaves a chain that
// verifies, and the job deletes the rest and nothing else.
func testAuditPruneStopped(t *testing.T, f *fixture) {
	ctx := context.Background()
	user := f.member(t, "carol", domain.RoleOwner)
	pruner, log := f.recorded(t)
	events := growAudit(t, f, 20)
	saveAnchor(t, f, onlyHead(t, f))
	remover, ok := f.stores.Audit.(domain.PrunedAuditRemover)
	if !ok {
		t.Fatal("the store does not implement PrunedAuditRemover")
	}
	if n, err := remover.RemovePrunedAuditEvents(ctx, 100); err != nil || n != 0 {
		t.Fatalf("without a prune: %d deleted, %v; want 0", n, err)
	}

	log.refusing("DELETE FROM audit_events")
	if _, err := pruner.PruneAudit(ctx, 1, pruneRequest(events, 9), oldEnough()); err != nil {
		t.Fatalf("a prune that is recorded failed: %v", err)
	}
	stored := allAuditEvents(t, f)
	if len(stored) != len(events)+1 {
		t.Fatalf("%d events stored after the stop, want all %d and audit.pruned", len(stored), len(events))
	}
	if err := f.stores.Access.CreateAPIToken(ctx, seedToken(user.ID, 1)); err != nil {
		t.Fatal(err)
	}
	retained := len(events) - 10 + 2
	if got := mustVerify(t, f); !got.Valid || got.Events != retained || got.Checkpoint == nil {
		t.Errorf("verification after the stop = %+v, want %d intact events after a checkpoint", got, retained)
	}
	if head := onlyHead(t, f); head.Events != retained || head.CheckpointHash != events[9].Hash {
		t.Errorf("head after the stop = %+v, want %d events and the new checkpoint", head, retained)
	}
	if _, err := pruner.PruneAudit(ctx, 1, pruneRequest(events, 9), oldEnough()); err == nil {
		t.Error("the same prune was accepted twice")
	}

	if _, err := remover.RemovePrunedAuditEvents(ctx, 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("without a limit = %v, want ErrInvalidInput", err)
	}
	for _, want := range []int{7, 3, 0} {
		if n, err := remover.RemovePrunedAuditEvents(ctx, 7); err != nil || n != want {
			t.Fatalf("the job deleted %d, %v; want %d", n, err, want)
		}
	}
	if left := allAuditEvents(t, f); len(left) != retained || left[0].ID != events[10].ID {
		t.Errorf("%d events left from %d on, want %d from %d on", len(left), left[0].ID, retained, events[10].ID)
	}
	if got := mustVerify(t, f); !got.Valid || got.Events != retained {
		t.Errorf("verification after the job = %+v", got)
	}
}

// testAuditPrunesAtOnce: a second prune, recorded while the first one or a
// verification still reads, is no broken chain, and only one of two is recorded.
func testAuditPrunesAtOnce(t *testing.T, f *fixture) {
	ctx := context.Background()
	reader, log := f.recorded(t)
	events := growAudit(t, f, 1500)
	// between prunes up to an event once the reader has its first page.
	between := func(upTo, count int) {
		pages := 0
		log.before(func(query string) {
			if !strings.Contains(query, "actor_token_id") || !strings.HasPrefix(query, "SELECT id") {
				return
			}
			if pages++; pages == 2 {
				limited, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				if _, err := f.stores.Audit.PruneAudit(limited, 1, domain.AuditPruneRequest{BeforeID: events[upTo].ID + 1,
					ArchiveHeadHash: events[upTo].Hash, ArchiveCount: count}, oldEnough()); err != nil {
					t.Errorf("the prune in between: %v", err)
				}
			}
		})
	}
	between(1099, 1100)
	got, err := reader.VerifyAuditChain(ctx, 1)
	if err != nil || !got.Valid || got.Checkpoint == nil {
		t.Errorf("verification beside a prune = %+v, %v; want intact, from the new checkpoint", got, err)
	}

	events = growAudit(t, f, 1500)
	between(1199, 1200)
	_, err = reader.PruneAudit(ctx, 1, pruneRequest(events, 1399), oldEnough())
	log.before(nil)
	if !errors.Is(err, domain.ErrAuditArchiveMismatch) {
		t.Errorf("a prune whose range another one shortened = %v, want ErrAuditArchiveMismatch", err)
	}
	var checkpoints int
	if err := f.stores.DB.QueryRow(`SELECT COUNT(*) FROM audit_checkpoints`).Scan(&checkpoints); err != nil || checkpoints != 2 {
		t.Errorf("checkpoints = %d, %v; want the 2 that succeeded", checkpoints, err)
	}
	if got := mustVerify(t, f); !got.Valid {
		t.Errorf("verification = %+v", got)
	}
}

// testAuditHeadsReadOnlyWhatIsNew: a pass counts on from the last anchor.
func testAuditHeadsReadOnlyWhatIsNew(t *testing.T, f *fixture) {
	events := growAudit(t, f, 20)
	head := onlyHead(t, f)
	if head.Events != 20 || head.EventID != events[19].ID {
		t.Fatalf("first head = %+v, want 20 events", head)
	}
	// An anchor that says more than is there shows whether it is counted again.
	head.Events = 1020
	saveAnchor(t, f, head)
	events = growAudit(t, f, 5)
	if head = onlyHead(t, f); head.Events != 1025 || head.EventID != events[24].ID {
		t.Errorf("head after 5 more = %+v, want 1025: the anchored ones are not read again", head)
	}
	// A prune takes off what it removed, whether it ends before the anchored
	// event or after it.
	if _, err := f.stores.Audit.PruneAudit(context.Background(), 1, pruneRequest(events, 9), oldEnough()); err != nil {
		t.Fatal(err)
	}
	if head = onlyHead(t, f); head.Events != 1025-10+1 || head.CheckpointHash != events[9].Hash {
		t.Errorf("head after a prune = %+v, want 1016 and its checkpoint", head)
	}
	saveAnchor(t, f, head)
	if head = onlyHead(t, f); head.Events != 1016 {
		t.Errorf("head after an anchor behind a prune = %+v, want 1016", head)
	}
	events = growAudit(t, f, 3)
	if _, err := f.stores.Audit.PruneAudit(context.Background(), 1, pruneRequest(events, len(events)-2), oldEnough()); err != nil {
		t.Fatal(err)
	}
	if head = onlyHead(t, f); head.Events != 2 {
		t.Errorf("head after a prune past the anchor = %+v, want 2", head)
	}
	// An anchor of another history, as after a restored backup, is not used.
	head.Hash, head.Events = strings.Repeat("0", 64), 5000
	saveAnchor(t, f, head)
	if head = onlyHead(t, f); head.Events != 2 {
		t.Errorf("head with an anchor that does not fit = %+v, want 2", head)
	}
}
