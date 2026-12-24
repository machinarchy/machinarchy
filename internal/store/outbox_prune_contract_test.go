package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/eventing"
)

// Old events go in batches, whichever group they are for; an event that is
// pending, ended recently or is still needed by another group stays (145.15).
func testOutboxPruneBatches(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := f.newWorkspace(t, "outbox-prune")
	db := f.raw(t)
	now := time.Now().UTC()
	day := 24 * time.Hour
	event := func(id string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, fmt.Sprintf(`INSERT INTO outbox_events (event_id, event_type, schema_version, occurred_at, producer,
			workspace_id, subject_kind, subject_id, subject_generation, subject_revision, payload, created_at)
			VALUES ('%s', 'x', 1, 'x', 'test', %d, 'host', 'h', 1, 1, '{}', 'x')`, id, ws)); err != nil {
			t.Fatal(err)
		}
	}
	// ended is how long ago a delivery ended; 0 means it did not.
	delivery := func(id, group string, delivered, quarantined time.Duration) {
		t.Helper()
		at := func(ago time.Duration) int64 {
			if ago == 0 {
				return 0
			}
			return now.Add(-ago).UnixNano()
		}
		if _, err := db.ExecContext(ctx, fmt.Sprintf(`INSERT INTO outbox_deliveries (event_id, consumer_group, available_at_ns, delivered_at_ns, quarantined_at_ns)
			VALUES ('%s', '%s', 1, %d, %d)`, id, group, at(delivered), at(quarantined))); err != nil {
			t.Fatal(err)
		}
	}
	const main, other = eventing.ConsumerControlManager, "runtime-config-notification"
	for i := range 5 {
		id := fmt.Sprintf("old-%d", i)
		event(id)
		delivery(id, main, 8*day, 0)
	}
	event("old-other")
	delivery("old-other", other, 8*day, 0)
	event("old-quarantined")
	delivery("old-quarantined", main, 0, 31*day)
	event("old-both")
	delivery("old-both", main, 8*day, 0)
	delivery("old-both", other, 0, 31*day)

	event("keep-pending")
	delivery("keep-pending", main, 0, 0)
	event("keep-recent")
	delivery("keep-recent", main, 6*day, 0)
	event("keep-quarantined")
	delivery("keep-quarantined", main, 0, 29*day)
	event("keep-needed") // the oldest: it must not hold back the others
	delivery("keep-needed", main, 90*day, 0)
	delivery("keep-needed", other, 0, 0)
	event("keep-undelivered")

	if _, err := f.stores.Outbox.Prune(ctx, now, 0); err == nil {
		t.Fatal("a zero limit was accepted")
	}
	var batches []int64
	for range 4 {
		n, err := f.stores.Outbox.Prune(ctx, now, 3)
		if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, n)
	}
	if fmt.Sprint(batches) != "[3 3 2 0]" {
		t.Fatalf("batches = %v, want [3 3 2 0]", batches)
	}
	rows, err := db.QueryContext(ctx, `SELECT event_id FROM outbox_events ORDER BY event_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var left []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left = append(left, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(left, " "); got != "keep-needed keep-pending keep-quarantined keep-recent keep-undelivered" {
		t.Fatalf("events left: %s", got)
	}
}
