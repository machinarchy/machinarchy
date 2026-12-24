package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources"
)

// seedHistory writes n finished agent runs with one target each, already swept,
// each linked to a plan of its own, and refreshes the planner's statistics.
func seedHistory(t *testing.T, f *fixture, ws domain.WorkspaceID, n int) {
	t.Helper()
	ctx := context.Background()
	db := f.raw(t)
	numbers := fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) `, n)
	old := time.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339Nano)
	for _, statement := range []string{
		`INSERT INTO operations (id, workspace_id, task_name, state, revision, spec_encrypted, created_at, finished_at, output_swept)
			` + numbers + fmt.Sprintf(`SELECT 'h-' || i, %d, 'host.facts', 'Succeeded', 3, 'x', '%s', '%s', TRUE FROM n`, ws, old, old),
		`INSERT INTO operation_targets (operation_id, host_id, host_generation, display_name, state)
			` + numbers + `SELECT 'h-' || i, 'host', 1, 'host', 'Succeeded' FROM n`,
		`INSERT INTO operation_agent_commands (command_id, operation_id, host_id, workspace_id, agent_id, agent_operation_id, type, state,
			next_attempt_at_ns, created_at_ns, expires_at_ns, result_due_at_ns)
			` + numbers + fmt.Sprintf(`SELECT 'c-' || i, 'h-' || i, 'host', %d, 'agent', 'a-' || i, 'operation.request', 'delivered', 1, 1, 2, 3 FROM n`, ws),
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("seed history: %v\n%s", err, statement)
		}
	}
	// Plans hang on an assignment, which these queries do not read: one
	// connection leaves the foreign keys unchecked.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, statement := range []string{
		f.pick(`PRAGMA foreign_keys = OFF`, `SET session_replication_role = replica`),
		`INSERT INTO config_plans (id, workspace_id, assignment_id, body, created_at) ` + numbers +
			fmt.Sprintf(`SELECT 'p-' || i, %d, 'assignment', '{}', '%s' FROM n`, ws, old),
		`INSERT INTO config_plan_operations (plan_id, operation_id) ` + numbers + `SELECT 'p-' || i, 'h-' || i FROM n`,
		f.pick(`PRAGMA foreign_keys = ON`, `SET session_replication_role = DEFAULT`),
		`ANALYZE`,
	} {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			t.Fatalf("seed plans: %v\n%s", err, statement)
		}
	}
}

// explain returns the query plan of the engine, one step per line.
func explain(t *testing.T, f *fixture, db *sql.DB, query string, args ...any) string {
	t.Helper()
	if f.engine == "postgres" {
		n := 0
		query = "EXPLAIN " + bindDollar(query, &n)
	} else {
		query = "EXPLAIN QUERY PLAN " + query
	}
	rows, err := db.QueryContext(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		var id, parent, unused int
		into := []any{&line}
		if f.engine != "postgres" {
			into = []any{&id, &parent, &unused, &line}
		}
		if err := rows.Scan(into...); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "\n")
}

// Three reads run often, or while an agent waits: late agent commands, runs
// whose output is due for clearing, and the plan of a run. Each must use the
// index made for it, so finished work costs them nothing (109.7).
func testHistoryPlans(t *testing.T, f *fixture) {
	ws := f.newWorkspace(t, "history")
	seedHistory(t, f, ws, 3000)
	db := f.raw(t)
	now := time.Now()
	for _, tc := range []struct {
		name, query, index string
		args               []any
	}{
		{"late agent commands", resources.OverdueCapabilityTargetsQuery, "idx_operation_targets_running",
			[]any{string(resource.AgentCommandRequest), now.UnixNano(), 100}},
		{"output to clear", resources.UnsweptOperationsQuery, "idx_operations_unswept",
			[]any{now.UTC().Format(time.RFC3339Nano), 100}},
		{"plan of a run", resources.ConfigPlanByOperationQuery, "idx_config_plan_operations_operation",
			[]any{int64(ws), "h-7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := explain(t, f, db, tc.query, tc.args...)
			whole := strings.Contains(plan, "Seq Scan")
			for _, line := range strings.Split(plan, "\n") {
				// SQLite: a scan is whole unless it walks the partial index.
				whole = whole || (strings.HasPrefix(line, "SCAN ") && !strings.Contains(line, tc.index))
			}
			if whole || !strings.Contains(plan, tc.index) {
				t.Fatalf("%s reads a whole table or misses %s on %s:\n%s", tc.name, tc.index, f.engine, plan)
			}
			t.Logf("plan:\n%s", plan)
		})
	}
}

// A sweep marks what it looked at, also runs without output, so the next one
// starts behind them. The limit counts all runs looked at: a page of runs
// without output must not end the sweep before the runs that have some.
func testOutputSweepLooksOnce(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := f.newWorkspace(t, "sweep-once")
	seedHistory(t, f, ws, 5)
	db := f.raw(t)
	for _, statement := range []string{
		`UPDATE operations SET output_swept = FALSE`,
		`UPDATE operation_targets SET output = 'sealed' WHERE operation_id = 'h-5'`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	expirer := f.stores.Operations.(resource.OutputExpirer)
	var got []resource.OutputExpiry
	for range 4 {
		expired, err := expirer.ExpireOperationOutput(ctx, time.Now(), 2)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, expired)
	}
	want := []resource.OutputExpiry{{Examined: 2}, {Examined: 2}, {Examined: 1, Operations: 1, Targets: 1}, {}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("sweeps = %+v, want %+v", got, want)
	}
}
