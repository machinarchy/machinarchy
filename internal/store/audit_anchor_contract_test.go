package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
)

func testAuditAnchors(t *testing.T, f *fixture) {
	ctx := context.Background()
	events := seedAuditEvents(t, f, 3)
	heads, err := f.stores.AuditAnchors.AuditHeads(ctx)
	if err != nil || len(heads) != 1 {
		t.Fatalf("AuditHeads() = %+v, %v", heads, err)
	}
	newest := events[len(events)-1]
	if h := heads[0]; h.WorkspaceID != 1 || h.EventID != newest.ID || h.Hash != newest.Hash || h.Events != len(events) || h.CheckpointHash != "" {
		t.Errorf("head = %+v, want workspace 1, event %d, hash %s, %d events", h, newest.ID, newest.Hash, len(events))
	}
	if age := time.Since(heads[0].FirstEventAt); age < 0 || age > time.Minute {
		t.Errorf("head.FirstEventAt = %v, want the time of the oldest event (just now)", heads[0].FirstEventAt)
	}
	if last, err := f.stores.AuditAnchors.LastAnchor(ctx, 1); err != nil || last != nil {
		t.Fatalf("LastAnchor() before any anchor = %+v, %v", last, err)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	first := auditanchor.NewRecord(1, newest.ID, newest.Hash, len(events), "", "", at)
	if err := f.stores.AuditAnchors.SaveAnchor(ctx, first, at); err != nil {
		t.Fatal(err)
	}
	second := auditanchor.NewRecord(1, newest.ID+1, "h", 1, "cp", first.AnchorHash, at.Add(time.Minute))
	if err := f.stores.AuditAnchors.SaveAnchor(ctx, second, at.Add(time.Minute)); err != nil {
		t.Fatalf("saving the next anchor replaces the first: %v", err)
	}
	last, err := f.stores.AuditAnchors.LastAnchor(ctx, 1)
	if err != nil || last == nil || last.AnchorHash != second.AnchorHash || last.EventID != newest.ID+1 || last.CheckpointHash != "cp" ||
		!last.AnchoredAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("LastAnchor() = %+v, %v", last, err)
	}
	if other, err := f.stores.AuditAnchors.LastAnchor(ctx, 2); err != nil || other != nil {
		t.Errorf("another workspace's anchor = %+v, %v; want none", other, err)
	}
}
