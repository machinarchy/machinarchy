package store_test

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testBacklog seeds rows directly: the counts depend on the stored form only.
func testBacklog(t *testing.T, f *fixture) {
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if f.engine == "postgres" {
			for i := 1; strings.Contains(query, "?"); i++ {
				query = strings.Replace(query, "?", fmt.Sprintf("$%d", i), 1)
			}
		}
		if _, err := f.stores.DB.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	empty, err := f.stores.Operations.Backlog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if empty.PendingApprovals != 0 || empty.SuspendedSchedules != 0 || len(empty.Hosts) != 0 ||
		!empty.OldestQueued.IsZero() || !empty.OldestUndelivered.IsZero() {
		t.Fatalf("empty store: %+v", empty)
	}

	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	at := func(minutes int) string {
		return base.Add(time.Duration(minutes) * time.Minute).Format("2006-01-02T15:04:05.000000000Z")
	}
	operation := func(id, state, created string) {
		exec(`INSERT INTO operations (id, workspace_id, task_name, state, revision, spec_encrypted, created_at)
			VALUES (?, 1, 'command', ?, 1, 'x', ?)`, id, state, created)
	}
	operation("op-waiting", "PendingApproval", at(0))
	operation("op-approved", "Queued", at(1)) // asked early, approved late
	exec(`INSERT INTO operation_approvals (operation_id, expires_at, decision, decided_by_user_id, decided_at)
		VALUES ('op-approved', ?, 'approved', 1, ?)`, at(600), at(30))
	operation("op-queued", "Queued", at(10))
	operation("op-done", "Succeeded", at(-100))

	host := func(id, phase, conditions string) {
		exec(`INSERT INTO managed_hosts (id, workspace_id, name, desired_presence, generation, revision, phase, conditions, created_at, updated_at)
			VALUES (?, 1, ?, 'Managed', 1, 1, ?, ?, ?, ?)`, id, id, phase, conditions, at(0), at(0))
	}
	ready := func(status, reason string) string {
		return fmt.Sprintf(`[{"type":"Reachable","status":"False","reason":"ConnectionRefused"},{"type":"Ready","status":%q,"reason":%q}]`, status, reason)
	}
	host("h1", "Active", ready("True", "Connected"))
	host("h2", "Active", ready("True", "Connected"))
	host("h3", "Active", ready("False", "ConnectionTimedOut"))
	host("h4", "Pending", ready("False", "HostKeyPendingApproval"))
	host("h5", "Pending", "null")
	host("h6", "Pending", "[]")

	schedule := func(id, suspended string) {
		exec(`INSERT INTO schedules (id, workspace_id, name, definition_sealed, enabled, runs_as_user_id, suspended_reason, revision, created_at, updated_at, created_by)
			VALUES (?, 1, ?, 'x', TRUE, 1, ?, 1, ?, ?, 1)`, id, id, suspended, at(0), at(0))
	}
	schedule("s1", "")
	schedule("s2", "the owner left")

	event := func(id, created string, delivered, quarantined int) {
		exec(`INSERT INTO outbox_events (event_id, event_type, schema_version, occurred_at, producer, workspace_id,
			subject_kind, subject_id, subject_generation, subject_revision, payload, created_at)
			VALUES (?, 'test', 1, ?, 'test', 1, 'Host', 'h1', 1, 1, '{}', ?)`, id, created, created)
		exec(`INSERT INTO outbox_deliveries (event_id, consumer_group, available_at_ns, delivered_at_ns, quarantined_at_ns)
			VALUES (?, 'control-manager', 1, ?, ?)`, id, delivered, quarantined)
	}
	event("delivered", at(-50), 1, 0)
	event("quarantined", at(-40), 0, 1)
	event("waiting", at(5), 0, 0)
	event("newer", at(20), 0, 0)

	got, err := f.stores.Operations.Backlog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantHosts := map[string]int{resource.HostCountHealthy: 2, resource.HostCountUnreachable: 1,
		resource.HostCountKeyCheck: 1, resource.HostCountChecking: 2}
	if got.PendingApprovals != 1 || got.SuspendedSchedules != 1 || !maps.Equal(got.Hosts, wantHosts) {
		t.Fatalf("counts: %+v", got)
	}
	if want := base.Add(10 * time.Minute); !got.OldestQueued.Equal(want) {
		t.Fatalf("oldest queued = %s, want %s", got.OldestQueued, want)
	}
	if want := base.Add(5 * time.Minute); !got.OldestUndelivered.Equal(want) {
		t.Fatalf("oldest undelivered = %s, want %s", got.OldestUndelivered, want)
	}
}
