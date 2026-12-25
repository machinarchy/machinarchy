package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/accounts"
	"github.com/machinarchy/machinarchy/internal/store/resources"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// seedLists writes n plans, rollouts, workflow runs and audit events, every
// tenth of ws. Two of each share a moment, so the ID decides their order.
func seedLists(t *testing.T, f *fixture, ws domain.WorkspaceID, n int) {
	t.Helper()
	ctx := context.Background()
	// Rows hang on assignments and workflows, which the lists do not read: one
	// connection leaves the foreign keys unchecked.
	conn, err := f.raw(t).Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	numbers := fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) `, n)
	space := fmt.Sprintf(`CASE WHEN i %% 10 = 0 THEN %d ELSE %d END`, ws, ws+1000)
	at := `'2026-01-01T00:' || (10 + i / 2 % 50) || ':' || (10 + i / 100 % 50) || 'Z'`
	id := `'00000000-0000-4000-8000-' || (100000000000 + i * 7919 % 100003)` // not in the order of time
	statements := []string{
		f.pick(`PRAGMA foreign_keys = OFF`, `SET session_replication_role = replica`),
		`INSERT INTO config_plans (id, workspace_id, assignment_id, body, created_at) ` + numbers +
			`SELECT ` + id + `, ` + space + `, 'a-' || (i % 30), '{"id":"' || ` + id + ` || '"}', ` + at + ` FROM n`,
		`INSERT INTO config_rollouts (id, workspace_id, assignment_id, plan_id, state, reason, batch_size, failure_threshold, released_batch,
			failures, total_failures, actor_user_id, actor_token_id, confirmed_environments, approval, created_at, updated_at, expires_at, version) ` + numbers +
			`SELECT ` + id + `, ` + space + `, 'a-' || i, 'p', CASE WHEN i % 250 = 0 THEN 'pending_approval' WHEN i % 330 = 0 THEN 'running'
			WHEN i % 3 = 0 THEN 'aborted' ELSE 'completed' END, '', 1, 1, 1, 0, 0, 1, 0, '[]', 'null', ` + at + `, ` + at + `, ` + at + `, 1 FROM n`,
		`INSERT INTO config_rollout_hosts (rollout_id, position, host_id, batch, target, items, state, error_class, operation_id) ` + numbers +
			`SELECT ` + id + `, 0, 'h', 1, '{}', '[]', CASE WHEN i % 500 IN (0, 10) THEN 'released' ELSE 'succeeded' END, '', '' FROM n`,
		`INSERT INTO workflow_runs (id, workspace_id, workflow_id, workflow_version, document_sha256, state, reason, batch_size, failure_threshold,
			targets, batch, step, failures, total_failures, actor_user_id, actor_token_id, confirmed_environments, approval, step_approvals,
			created_by_user_id, created_at, updated_at, expires_at, revision) ` + numbers +
			`SELECT ` + id + `, ` + space + `, 'f-' || (i % 3), 1, 'x', CASE WHEN i % 250 = 0 THEN 'paused' WHEN i % 3 = 0 THEN 'aborted' ELSE 'completed' END,
			'', 1, 1, '[]', 1, 1, 0, 0, 1, 0, '[]', 'null', '[]', 1, ` + at + `, ` + at + `, ` + at + `, 1 FROM n`,
		`INSERT INTO workflow_run_results (run_id, step, host_id, step_id, state, error_class, operation_id, started_at, due_at, finished_at) ` + numbers +
			`SELECT ` + id + `, 0, 'h', 's', CASE WHEN i % 500 IN (0, 10) THEN 'running' ELSE 'succeeded' END, '', '', '', '', '' FROM n`,
		// Of the events of one assignment few name the same plan. One names it in
		// another detail only, which is no match.
		`INSERT INTO audit_events (workspace_id, occurred_at, action, target_type, target_id, details, prev_hash, hash) ` + numbers +
			`SELECT ` + space + `, ` + at + `, 'act-' || (i % 7), CASE WHEN i % 40 = 0 THEN 'operation' ELSE 'config_assignment' END, 't-' || (i % 60),
			CASE WHEN i % 90 = 0 THEN '{"name":"\"plan_id\":\"abc-1\"","revision":"1"}' WHEN i % 20 = 0 THEN '{"name":"x"}'
			ELSE '{"name":"x","plan_id":"abc-' || (i % 170 / 10) || '","revision":"1"}' END, '', '' FROM n`,
		f.pick(`PRAGMA foreign_keys = ON`, `SET session_replication_role = DEFAULT`),
		// SQLite plans without statistics, as on a server.
		f.pick(`SELECT 1`, `ANALYZE`),
	}
	for _, statement := range statements {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			t.Fatalf("seed lists: %v\n%s", err, statement)
		}
	}
}

// column runs a query and returns one column as text, in order.
func column(t *testing.T, f *fixture, db *sql.DB, name, query string, args ...any) []string {
	t.Helper()
	if f.engine == "postgres" {
		n := 0
		query = bindDollar(query, &n)
	}
	rows, err := db.QueryContext(context.Background(), query, args...)
	if err != nil {
		t.Fatalf("%v\n%s", err, query)
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for rows.Next() {
		values := make([]sql.NullString, len(names))
		into := make([]any, len(names))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			t.Fatal(err)
		}
		for i := range names {
			if names[i] == name {
				found = append(found, values[i].String)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

// Lists and searches walk an index and return the rows the queries before
// 145.29 returned, in the same order. Those queries are kept here.
func testListPlans(t *testing.T, f *fixture) {
	ws := f.newWorkspace(t, "lists")
	seedLists(t, f, ws, 6000)
	db := f.raw(t)
	must := func(query string, args []any, err error) (string, []any) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return query, args
	}
	// used fails unless the plan of the engine reads index and sorts nothing.
	used := func(name, index string, sorts bool, query string, args []any) {
		t.Helper()
		plan := explain(t, f, db, query, args...)
		if !strings.Contains(plan, index) || !sorts && (strings.Contains(plan, "Sort") || strings.Contains(plan, "TEMP B-TREE")) {
			t.Errorf("%s misses %s or sorts on %s:\n%s", name, index, f.engine, plan)
		}
	}
	same := func(name string, got, want []string, atLeast int) {
		t.Helper()
		if len(want) < atLeast || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %d rows, want the %d of the old query (at least %d)\ngot  %v\nwant %v", name, len(got), len(want), atLeast, got, want)
		}
	}
	const page = 40

	// pages walks a list with a cursor by both queries.
	pages := func(name, index, table, where string, extra []any, atLeast int, build func(after string) (string, []any)) {
		t.Helper()
		var created, id string
		var seen []string
		for after := ""; ; {
			query, args := build(after)
			old, oldArgs := `SELECT id FROM `+table+` WHERE workspace_id=?`+where, append([]any{ws}, extra...)
			if after != "" {
				old += ` AND (created_at<? OR (created_at=? AND id<?))`
				oldArgs = append(oldArgs, created, created, id)
			}
			want := column(t, f, db, "id", old+` ORDER BY created_at DESC,id DESC LIMIT ?`, append(oldArgs, page)...)
			key := "id"
			if table == "config_plans" {
				key = "body"
				for i := range want {
					want[i] = `{"id":"` + want[i] + `"}`
				}
			}
			same(name, column(t, f, db, key, query, args...), want, 0)
			if len(seen) == 0 || len(seen) == page {
				used(name, index, false, query, args)
			}
			seen = append(seen, want...)
			if len(want) < page {
				break
			}
			id = strings.TrimSuffix(strings.TrimPrefix(want[len(want)-1], `{"id":"`), `"}`)
			created = column(t, f, db, "created_at", `SELECT created_at FROM `+table+` WHERE id=?`, id)[0]
			after = resource.OperationCursor(created, resource.ID(id))
			if table == "workflow_runs" {
				after = id
			}
		}
		if len(seen) < atLeast {
			t.Errorf("%s: %d rows in all, want at least %d", name, len(seen), atLeast)
		}
	}
	plans := func(assignment resource.ID) func(string) (string, []any) {
		return func(after string) (string, []any) {
			return must(resources.ConfigPlanListQuery(resource.ConfigPlanListFilter{WorkspaceID: ws, AssignmentID: assignment, After: after, Limit: page}))
		}
	}
	pages("plans", "config_plans_workspace", "config_plans", "", nil, 600, plans(""))
	pages("plans of an assignment", "config_plans_assignment", "config_plans", " AND assignment_id=?", []any{"a-10"}, 200, plans("a-10"))
	rollouts := func(state resource.ConfigRolloutState) func(string) (string, []any) {
		return func(after string) (string, []any) {
			return must(resources.ConfigRolloutListQuery(resource.ConfigRolloutListFilter{WorkspaceID: ws, State: state, After: after, Limit: page}))
		}
	}
	pages("rollouts", "config_rollouts_workspace", "config_rollouts", "", nil, 600, rollouts(""))
	pages("rollouts by state", "config_rollouts_state", "config_rollouts", " AND state=?", []any{"pending_approval"}, 20, rollouts("pending_approval"))
	pages("workflow runs", "workflow_runs_workflow", "workflow_runs", " AND workflow_id=?", []any{"f-1"}, 200, func(after string) (string, []any) {
		return resources.WorkflowRunListQuery(ws, "f-1", resource.ID(after), page)
	})

	for _, tc := range []struct{ name, query, table, children, key, busy, open, busyIndex string }{
		{"active rollouts", resources.ActiveConfigRolloutKeysQuery, "config_rollouts", "config_rollout_hosts", "rollout_id", "released",
			"config_rollouts_open", "config_rollout_hosts_released"},
		{"active workflow runs", resources.ActiveWorkflowRunKeysQuery, "workflow_runs", "workflow_run_results", "run_id", "running",
			"workflow_runs_open", "workflow_run_results_running"},
	} {
		old := `SELECT r.workspace_id,r.id FROM ` + tc.table + ` r WHERE (r.workspace_id>? OR (r.workspace_id=? AND r.id>?))
			AND (r.state NOT IN ('completed','aborted') OR EXISTS(SELECT 1 FROM ` + tc.children + ` x WHERE x.` + tc.key + `=r.id AND x.state='` + tc.busy + `'))
			ORDER BY r.workspace_id,r.id LIMIT ?`
		all := column(t, f, db, "id", old, 0, 0, "", 1000)
		same(tc.name, column(t, f, db, "id", tc.query, 0, "", 1000), all, 30)
		// A page that starts within a workspace and ends in the next.
		same(tc.name+" from a key", column(t, f, db, "id", tc.query, int64(ws), all[3], 25), column(t, f, db, "id", old, int64(ws), int64(ws), all[3], 25), 25)
		used(tc.name, tc.open, true, tc.query, []any{0, "", 100})
		used(tc.name, tc.busyIndex, true, tc.query, []any{0, "", 100})
	}

	dialect := sqldialect.SQLite
	if f.engine == "postgres" {
		dialect = sqldialect.PostgreSQL
	}
	for _, tc := range []struct {
		name, index string
		filter      domain.AuditFilter
		atLeast     int
	}{
		{"events of a target", "idx_audit_events_target", domain.AuditFilter{TargetType: "config_assignment", TargetID: "t-10"}, 20},
		{"events of a plan", "idx_audit_events_plan", domain.AuditFilter{TargetType: "config_assignment", TargetID: "t-10", PlanID: "abc-1"}, 2},
		{"older events of a plan", "idx_audit_events_plan", domain.AuditFilter{TargetType: "config_assignment", TargetID: "t-10", PlanID: "abc-1", BeforeID: 5000}, 2},
		{"events that name a plan", "", domain.AuditFilter{PlanID: "abc-1"}, 10},
	} {
		tc.filter.Limit = 100
		query, args := accounts.AuditListQuery(dialect, ws, tc.filter)
		old, oldArgs := `SELECT id FROM audit_events WHERE workspace_id = ?`, []any{ws}
		if tc.filter.TargetID != "" {
			old += ` AND target_type = ? AND target_id = ?`
			oldArgs = append(oldArgs, tc.filter.TargetType, tc.filter.TargetID)
		}
		if tc.filter.PlanID != "" {
			old += ` AND details LIKE ?`
			oldArgs = append(oldArgs, `%"plan_id":"`+tc.filter.PlanID+`"%`)
		}
		if tc.filter.BeforeID > 0 {
			old += ` AND id < ?`
			oldArgs = append(oldArgs, tc.filter.BeforeID)
		}
		same(tc.name, column(t, f, db, "id", query, args...), column(t, f, db, "id", old+` ORDER BY id DESC LIMIT 100`, oldArgs...), tc.atLeast)
		if tc.index != "" {
			used(tc.name, tc.index, false, query, args)
		}
	}
}
