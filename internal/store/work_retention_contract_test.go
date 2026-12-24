package store_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/resources"
)

// oldWork writes finished and unfinished work straight into the tables. IDs
// are the names a test gives, so that it can say what is left.
type oldWork struct {
	t   *testing.T
	f   *fixture
	ws  domain.WorkspaceID
	cfg resource.ID
	// cutoff is the age the test deletes at; at(h) is h hours from it.
	cutoff time.Time
}

type row map[string]any

func newOldWork(t *testing.T, f *fixture, name string) *oldWork {
	t.Helper()
	ws := f.newWorkspace(t, name)
	c := createConfiguration(t, f.stores.ResourceHosts.(resource.ConfigurationRepository), ws, name)
	return &oldWork{t: t, f: f, ws: ws, cfg: c.ID, cutoff: time.Now().UTC().Add(-48 * time.Hour)}
}

func (w *oldWork) at(hours float64) string {
	return w.cutoff.Add(time.Duration(hours * float64(time.Hour))).Format("2006-01-02T15:04:05.000000000Z07:00")
}

func (w *oldWork) insert(table string, values row) {
	w.t.Helper()
	columns := slices.Sorted(maps.Keys(values))
	var args []any
	for _, column := range columns {
		args = append(args, values[column])
	}
	w.exec(`INSERT INTO `+table+`(`+strings.Join(columns, ",")+`) VALUES(?`+strings.Repeat(",?", len(columns)-1)+`)`, args...)
}

func (w *oldWork) exec(query string, args ...any) {
	w.t.Helper()
	if w.f.engine == "postgres" {
		n := 0
		query = bindDollar(query, &n)
	}
	if _, err := w.f.stores.DB.ExecContext(context.Background(), query, args...); err != nil {
		w.t.Fatalf("%v\n%s", err, query)
	}
}

// run writes a run with one Host; ended nil means it still runs.
func (w *oldWork) run(id string, ended any, extra row) string {
	w.t.Helper()
	values := row{"id": id, "workspace_id": int64(w.ws), "task_name": "exec", "state": "Succeeded", "revision": 1,
		"spec_encrypted": "x", "created_at": w.at(-100), "finished_at": ended}
	if ended == nil {
		values["state"] = "Running"
	}
	maps.Copy(values, extra)
	w.insert("operations", values)
	w.insert("operation_targets", row{"operation_id": id, "host_id": "host", "host_generation": 1, "display_name": "host", "state": "Succeeded"})
	return id
}

func (w *oldWork) assignment(id string) string {
	w.t.Helper()
	w.insert("config_assignments", row{"id": id, "workspace_id": int64(w.ws), "name": id, "configuration_id": string(w.cfg), "revision": 1,
		"mode": "detect", "targets": "{}", "max_targets": 5, "confirm_environment": "", "accepted_hosts": "[]", "resource_version": 1,
		"created_at": w.at(-100), "updated_at": w.at(-100), "created_by": 1, "updated_by": 1, "updated_by_token": 0})
	return id
}

// plan writes a plan that observed with the given runs.
func (w *oldWork) plan(id, assignment string, created float64, runs ...string) string {
	w.t.Helper()
	w.insert("config_plans", row{"id": id, "workspace_id": int64(w.ws), "assignment_id": assignment, "body": "{}", "created_at": w.at(created)})
	for _, run := range runs {
		w.insert("config_plan_operations", row{"plan_id": id, "operation_id": run})
	}
	return id
}

func (w *oldWork) applied(plan string, runs ...string) {
	w.t.Helper()
	for _, run := range runs {
		w.insert("config_apply_operations", row{"plan_id": plan, "operation_id": run})
	}
}

// check writes a drift check. Its plan and run are named after it.
func (w *oldWork) check(id, assignment, finding string, started, ended float64) {
	w.t.Helper()
	plan, end := "", ""
	if finding != resource.FindingRefused {
		var finished any
		if finding != "" {
			finished = w.at(ended)
		}
		plan = w.plan("plan-"+id, assignment, started, w.run("run-"+id, finished, nil))
	}
	if finding != "" {
		end = w.at(ended)
	}
	w.insert("config_reconciliations", row{"id": id, "workspace_id": int64(w.ws), "assignment_id": assignment, "started_at": w.at(started),
		"body": "{}", "plan_id": plan, "finding": finding, "ended_at": end})
}

func (w *oldWork) rollout(id, assignment, plan, state string, updated float64, hostState string) {
	w.t.Helper()
	w.insert("config_rollouts", row{"id": id, "workspace_id": int64(w.ws), "assignment_id": assignment, "plan_id": plan, "state": state, "reason": "",
		"batch_size": 1, "failure_threshold": 1, "released_batch": 1, "failures": 0, "total_failures": 0, "actor_user_id": 1, "actor_token_id": 0,
		"confirmed_environments": "[]", "approval": "null", "created_at": w.at(-90), "updated_at": w.at(updated), "expires_at": w.at(-80), "version": 1})
	w.insert("config_rollout_hosts", row{"rollout_id": id, "position": 0, "host_id": "host", "batch": 1, "target": "{}", "items": "[]",
		"state": hostState, "error_class": "", "operation_id": ""})
}

func (w *oldWork) workflowRun(id, state string, updated float64, plans ...string) {
	w.t.Helper()
	workflow := "workflow-of-" + id
	w.insert("workflows", row{"id": workflow, "workspace_id": int64(w.ws), "name": workflow, "latest_version": 1, "created_at": w.at(-100), "created_by": 1})
	w.insert("workflow_runs", row{"id": id, "workspace_id": int64(w.ws), "workflow_id": workflow, "workflow_version": 1, "document_sha256": "x",
		"state": state, "reason": "", "batch_size": 1, "failure_threshold": 1, "targets": "{}", "batch": 1, "step": 0, "failures": 0, "total_failures": 0,
		"actor_user_id": 1, "actor_token_id": 0, "confirmed_environments": "[]", "approval": "null", "step_approvals": "[]", "created_by_user_id": 1,
		"created_at": w.at(-90), "updated_at": w.at(updated), "expires_at": w.at(-80), "revision": 1})
	for i, plan := range plans {
		w.insert("workflow_run_plans", row{"run_id": id, "step_id": fmt.Sprint(i), "applies": 1, "assignment_id": "x", "assignment_version": 1,
			"plan_id": plan, "plan_hash": "x", "changes": "{}"})
	}
}

func (w *oldWork) history(id string, created float64, runs ...string) {
	w.t.Helper()
	w.insert("config_plan_history", row{"id": id, "workspace_id": int64(w.ws), "assignment_id": "gone", "body": "{}", "created_at": w.at(created)})
	for _, run := range runs {
		w.insert("config_apply_history", row{"plan_id": id, "operation_id": run})
	}
}

func (w *oldWork) schedule(id string) {
	w.t.Helper()
	w.insert("schedules", row{"id": id, "workspace_id": int64(w.ws), "name": id, "definition_sealed": "x", "enabled": false,
		"runs_as_user_id": 1, "revision": 1, "created_at": w.at(-100), "updated_at": w.at(-100), "created_by": 1})
}

// sweep deletes one kind until nothing is left of it, limit things at a time.
func (w *oldWork) sweep(limit int, kinds ...resource.WorkKind) resource.WorkDeletion {
	w.t.Helper()
	var total resource.WorkDeletion
	for _, kind := range kinds {
		var after resource.WorkCursor
		for turn := 0; ; turn++ {
			got, err := w.f.stores.ResourceHosts.(resource.WorkDeleter).DeleteFinishedWork(context.Background(), kind, w.cutoff, after, limit)
			if err != nil {
				w.t.Fatalf("delete %s: %v", kind, err)
			}
			total.Operations += got.Operations
			total.Plans += got.Plans
			total.Checks += got.Checks
			total.WorkflowRuns += got.WorkflowRuns
			if got.Done {
				break
			}
			if after == got.Next || turn > 100 {
				w.t.Fatalf("%s makes no progress at %+v", kind, after)
			}
			after = got.Next
		}
	}
	return total
}

// left returns the sorted IDs in a table of the workspace.
func (w *oldWork) left(table string) []string {
	w.t.Helper()
	rows, err := w.f.stores.DB.QueryContext(context.Background(), fmt.Sprintf(`SELECT id FROM %s WHERE workspace_id=%d`, table, w.ws))
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			w.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	slices.Sort(ids)
	return ids
}

func (w *oldWork) wantLeft(table string, want ...string) {
	w.t.Helper()
	slices.Sort(want)
	if got := w.left(table); !slices.Equal(got, append([]string{}, want...)) {
		w.t.Errorf("%s left = %v\nwant %v", table, got, want)
	}
}

// wantNoLooseEnds fails when a row is left of something deleted, or a plan
// points to a run that is gone.
func (w *oldWork) wantNoLooseEnds() {
	w.t.Helper()
	for name, query := range map[string]string{
		"target without run":        `SELECT COUNT(*) FROM operation_targets WHERE operation_id NOT IN (SELECT id FROM operations)`,
		"plan without run":          `SELECT COUNT(*) FROM config_plan_operations WHERE operation_id NOT IN (SELECT id FROM operations)`,
		"apply without run":         `SELECT COUNT(*) FROM config_apply_operations WHERE operation_id NOT IN (SELECT id FROM operations)`,
		"history without run":       `SELECT COUNT(*) FROM config_apply_history WHERE operation_id NOT IN (SELECT id FROM operations)`,
		"check without plan":        `SELECT COUNT(*) FROM config_reconciliations WHERE plan_id<>'' AND plan_id NOT IN (SELECT id FROM config_plans)`,
		"link without plan":         `SELECT COUNT(*) FROM config_plan_operations WHERE plan_id NOT IN (SELECT id FROM config_plans)`,
		"rollout Host left behind":  `SELECT COUNT(*) FROM config_rollout_hosts WHERE rollout_id NOT IN (SELECT id FROM config_rollouts)`,
		"workflow plan left behind": `SELECT COUNT(*) FROM workflow_run_plans WHERE run_id NOT IN (SELECT id FROM workflow_runs)`,
	} {
		if n := countRows(w.t, w.f, query); n != 0 {
			w.t.Errorf("%s: %d rows", name, n)
		}
	}
}

func testDeleteQuietChecks(t *testing.T, f *fixture) {
	w := newOldWork(t, f, "quiet-checks")
	a := w.assignment("a")
	w.check("a1-clean", a, resource.FindingClean, -9, -8)
	w.check("a2-found", a, resource.FindingFound, -7, -6)
	w.check("a3-refused", a, resource.FindingRefused, -5, -5)
	// It started before the cutoff and ended after it: age counts from the end.
	w.check("a4-late", a, resource.FindingClean, -4, 1)
	w.check("a5-new", a, resource.FindingClean, 2, 3)
	// An assignment nobody checks any more keeps the last check that ended,
	// and the one that never did.
	b := w.assignment("b")
	w.check("b1-clean", b, resource.FindingClean, -9, -8)
	w.check("b2-last", b, resource.FindingClean, -7, -6)
	w.check("b3-running", b, "", -5, 0)
	// The plan of a clean check was applied: it is a change now.
	c := w.assignment("c")
	w.check("c1-applied", c, resource.FindingClean, -9, -8)
	w.applied("plan-c1-applied", w.run("apply-c1", w.at(-7), nil))
	w.check("c2-last", c, resource.FindingClean, -5, -4)
	w.applied("plan-c2-last", w.run("apply-c2", w.at(1), nil))
	// A check from before findings were recorded is no quiet check.
	d := w.assignment("d")
	w.check("d1-unmarked", d, resource.FindingFound, -9, -8)
	w.exec(`UPDATE config_reconciliations SET finding='', ended_at='' WHERE id='d1-unmarked'`)
	w.check("d2-last", d, resource.FindingClean, -5, -4)
	// The latest check found something, long ago.
	w.check("e1-found", w.assignment("e"), resource.FindingFound, -9, -8)

	got := w.sweep(1, resource.WorkQuietChecks)
	if got.Checks != 3 || got.Plans != 2 || got.Operations != 2 {
		t.Errorf("deleted %+v, want 3 checks with 2 plans and 2 runs", got)
	}
	left := []string{"a2-found", "a4-late", "a5-new", "b2-last", "b3-running", "c1-applied", "c2-last", "d1-unmarked", "d2-last", "e1-found"}
	w.wantLeft("config_reconciliations", left...)
	plans, runs := []string{}, []string{"apply-c1", "apply-c2"}
	for _, id := range left {
		plans, runs = append(plans, "plan-"+id), append(runs, "run-"+id)
	}
	w.wantLeft("config_plans", plans...)
	w.wantLeft("operations", runs...)
	w.wantNoLooseEnds()

	// At their own age the rest goes, but for the latest of each.
	w.sweep(1, resource.WorkPlans)
	w.wantLeft("config_reconciliations", "a4-late", "a5-new", "b2-last", "b3-running", "c2-last", "d2-last", "e1-found")
	w.wantNoLooseEnds()
}

// Checks from before findings were recorded count as found, also when their
// assignment was never checked again: all go but the last that ended.
func testDeleteUnmarkedChecks(t *testing.T, f *fixture) {
	w := newOldWork(t, f, "unmarked-checks")
	a := w.assignment("a")
	w.check("a1", a, resource.FindingFound, -29, -28)
	w.check("a2", a, resource.FindingFound, -19, -18)
	w.check("a3-last", a, resource.FindingFound, -9, -8)
	// A later check that still runs is not the last that ended.
	b := w.assignment("b")
	w.check("b1", b, resource.FindingFound, -29, -28)
	w.check("b2-last", b, resource.FindingFound, -19, -18)
	w.check("b3-running", b, "", -9, 0)
	// Nor is one that an older server recorded without its plan: it may run.
	c := w.assignment("c")
	w.check("c1-last", c, resource.FindingFound, -19, -18)
	w.check("c2-unlinked", c, "", -9, 0)
	w.exec(`UPDATE config_reconciliations SET finding='', ended_at=''`)
	w.exec(`UPDATE config_reconciliations SET plan_id='' WHERE id='c2-unlinked'`)

	w.sweep(1, resource.WorkQuietChecks)
	if got := len(w.left("config_reconciliations")); got != 8 {
		t.Errorf("%d checks left after the sweep of quiet ones, want all 8", got)
	}
	got := w.sweep(1, resource.WorkPlans)
	if got.Checks != 3 || got.Plans != 3 || got.Operations != 3 {
		t.Errorf("deleted %+v, want 3 checks with 3 plans and 3 runs", got)
	}
	w.wantLeft("config_reconciliations", "a3-last", "b2-last", "b3-running", "c1-last", "c2-unlinked")
	w.wantNoLooseEnds()
}

func testDeletePlans(t *testing.T, f *fixture) {
	w := newOldWork(t, f, "old-plans")
	old := func(id string) string { return w.run(id, w.at(-5), nil) }
	a := w.assignment("a")
	w.plan("p-reviewed", a, -20, old("r1"))
	w.plan("p-no-runs", a, -20)
	w.plan("p-new", a, 1, w.run("r2", w.at(2), nil))
	w.plan("p-ended-late", a, -1, w.run("r3", w.at(1), nil))
	w.plan("p-observing", a, -20, w.run("r4", nil, nil))
	w.applied(w.plan("p-applied", a, -20, old("r5")), old("r6"))
	w.applied(w.plan("p-applying", a, -20, old("r7")), w.run("r8", nil, row{"state": "PendingApproval"}))
	w.applied(w.plan("p-last-apply", a, -30, old("r9")), w.run("r10", w.at(-4), nil))

	// Rollouts: each assignment has a later apply, so only the rollout decides.
	rollout := func(name, state string, updated float64, host string, gate any) {
		x := w.assignment("x-" + name)
		plan := w.plan("p-"+name, x, -20, old("o-"+name))
		w.applied(plan, w.run("batch-"+name, w.at(-6), row{"owner_kind": resource.RolloutOwnerKind, "owner_id": "ro-" + name}))
		w.run("gate-"+name, gate, row{"owner_kind": resource.RolloutOwnerKind, "owner_id": "ro-" + name})
		w.rollout("ro-"+name, x, plan, state, updated, host)
		w.applied(w.plan("q-"+name, x, 1, w.run("oq-"+name, w.at(1), nil)), w.run("aq-"+name, w.at(1), nil))
	}
	rollout("done", string(resource.RolloutCompleted), -5, "succeeded", w.at(-5))
	rollout("waiting", string(resource.RolloutPendingApproval), -5, "pending", w.at(-5))
	rollout("paused", string(resource.RolloutPaused), -5, "pending", w.at(-5))
	rollout("late", string(resource.RolloutAborted), 1, "succeeded", w.at(-5))
	rollout("released", string(resource.RolloutAborted), -5, string(resource.RolloutHostReleased), w.at(-5))
	rollout("gating", string(resource.RolloutAborted), -5, "succeeded", nil)

	// A workflow run that still exists holds its plan.
	w.workflowRun("wr", string(resource.WorkflowRunPaused), -5, w.plan("p-in-workflow", a, -20, old("r11")))

	w.sweep(3, resource.WorkPlans)
	left := []string{"p-new", "p-ended-late", "p-observing", "p-applying", "p-last-apply", "p-in-workflow"}
	for _, name := range []string{"waiting", "paused", "late", "released", "gating"} {
		left = append(left, "p-"+name, "q-"+name)
	}
	w.wantLeft("config_plans", append(left, "q-done")...)
	w.wantLeft("config_rollouts", "ro-waiting", "ro-paused", "ro-late", "ro-released", "ro-gating")
	runs := w.left("operations")
	for _, id := range []string{"r1", "r5", "r6", "o-done", "batch-done", "gate-done"} {
		if slices.Contains(runs, id) {
			t.Errorf("run %s is left of a deleted plan", id)
		}
	}
	if len(runs) != 8+2+5*5 {
		t.Errorf("runs left = %d: %v", len(runs), runs)
	}
	w.wantNoLooseEnds()
}

func testDeleteWorkflowRuns(t *testing.T, f *fixture) {
	w := newOldWork(t, f, "old-workflows")
	owned := func(id, run string, ended any) string {
		return w.run(id, ended, row{"owner_kind": resource.WorkflowRunOwnerKind, "owner_id": run})
	}
	done, aborted := string(resource.WorkflowRunCompleted), string(resource.WorkflowRunAborted)
	a := w.assignment("a")
	// Its apply is not the latest: the run goes, then the plan it applied.
	p := w.plan("p-old", a, -20, w.run("o-old", w.at(-9), nil))
	w.workflowRun("w-old", done, -5, p)
	w.applied(p, owned("apply-old", "w-old", w.at(-8)))
	owned("exec-old", "w-old", w.at(-7))
	// The latest apply of the assignment.
	last := w.plan("p-last", a, -20, w.run("o-last", w.at(-9), nil))
	w.workflowRun("w-last", done, -5, last)
	w.applied(last, owned("apply-last", "w-last", w.at(-4)))
	w.workflowRun("w-waiting", string(resource.WorkflowRunPendingApproval), -5)
	w.workflowRun("w-paused", string(resource.WorkflowRunPaused), -5)
	w.workflowRun("w-new", done, 1)
	w.workflowRun("w-still", aborted, -5)
	owned("exec-still", "w-still", nil)
	w.workflowRun("w-empty", aborted, -5)

	got := w.sweep(2, resource.WorkWorkflowRuns)
	if got.WorkflowRuns != 2 || got.Operations != 1 {
		t.Errorf("deleted %+v, want 2 workflow runs and 1 run", got)
	}
	w.wantLeft("workflow_runs", "w-last", "w-waiting", "w-paused", "w-new", "w-still")
	// What applied a plan stays with it, so the plan can still be read.
	w.wantLeft("operations", "o-old", "apply-old", "o-last", "apply-last", "exec-still")
	w.wantNoLooseEnds()
	w.sweep(2, resource.WorkRuns)
	w.wantLeft("operations", "o-old", "apply-old", "o-last", "apply-last", "exec-still")
	w.sweep(2, resource.WorkPlans)
	w.wantLeft("config_plans", "p-last")
	w.wantLeft("operations", "o-last", "apply-last", "exec-still")
	w.wantNoLooseEnds()
}

// An apply that was rejected, expired or cancelled before it started changed
// nothing. It does not take the place of the last one that did.
func testLastApplyThatRan(t *testing.T, f *fixture) {
	w := newOldWork(t, f, "last-apply")
	never := row{"state": string(resource.OperationCancelled)}
	stopped := row{"state": string(resource.OperationCancelled), "started_at": w.at(-7)}
	observed := func(id string) string { return w.run(id, w.at(-20), nil) }

	a := w.assignment("a")
	w.applied(w.plan("a1-older", a, -30, observed("ro-a1")), w.run("ap-a1", w.at(-25), nil))
	w.applied(w.plan("a2-ran", a, -20, observed("ro-a2")), w.run("ap-a2", w.at(-9), nil))
	w.applied(w.plan("a3-rejected", a, -19, observed("ro-a3")), w.run("ap-a3", w.at(-6), never))
	// One that was stopped half way did change something.
	b := w.assignment("b")
	w.applied(w.plan("b1-older", b, -20, observed("ro-b1")), w.run("ap-b1", w.at(-9), nil))
	w.applied(w.plan("b2-stopped", b, -19, observed("ro-b2")), w.run("ap-b2", w.at(-6), stopped))
	// A workflow run that made the last apply.
	c := w.assignment("c")
	plan := w.plan("c1-workflow", c, -20, observed("ro-c1"))
	w.workflowRun("w-c", string(resource.WorkflowRunCompleted), -8, plan)
	w.applied(plan, w.run("ap-c1", w.at(-9), row{"owner_kind": resource.WorkflowRunOwnerKind, "owner_id": "w-c"}))
	w.applied(w.plan("c2-rejected", c, -19, observed("ro-c2")), w.run("ap-c2", w.at(-6), never))

	w.sweep(2, resource.WorkWorkflowRuns, resource.WorkPlans)
	w.wantLeft("workflow_runs", "w-c")
	w.wantLeft("config_plans", "a2-ran", "b2-stopped", "c1-workflow")
	w.wantNoLooseEnds()
}

func testDeletePlanHistory(t *testing.T, f *fixture) {
	w := newOldWork(t, f, "old-history")
	w.history("h-old", -20, w.run("r-old", w.at(-5), nil))
	w.history("h-late", -20, w.run("r-late", w.at(1), nil))
	w.history("h-running", -20, w.run("r-running", nil, nil))
	w.history("h-new", 1, w.run("r-new", w.at(2), nil))
	w.workflowRun("wr", string(resource.WorkflowRunPaused), -5, "h-in-workflow")
	w.history("h-in-workflow", -20, w.run("r-in-workflow", w.at(-5), nil))
	w.sweep(1, resource.WorkRuns, resource.WorkPlanHistory)
	w.wantLeft("config_plan_history", "h-late", "h-running", "h-new", "h-in-workflow")
	w.wantLeft("operations", "r-late", "r-running", "r-new", "r-in-workflow")
	w.wantNoLooseEnds()
}

func testDeleteRuns(t *testing.T, f *fixture) {
	w := newOldWork(t, f, "old-runs")
	w.run("old", w.at(-5), nil)
	w.run("just-old", w.at(-0.001), nil)
	w.run("cancelled", w.at(-5), row{"state": "Cancelled"})
	w.run("owner-gone", w.at(-5), row{"owner_kind": resource.RolloutOwnerKind, "owner_id": "nobody"})
	w.run("at-cutoff", w.at(0), nil)
	w.run("new", w.at(1), nil)
	w.run("running", nil, nil)
	w.run("waiting", nil, row{"state": "PendingApproval"})
	// A retry keeps the ID of a deleted run as text.
	w.run("retry", w.at(1), row{"retry_of": "old"})

	w.schedule("nightly")
	fired := func(id, schedule, state string, due float64) {
		w.run(id, w.at(due), row{"schedule_id": schedule, "scheduled_for": w.at(due), "state": state})
	}
	fired("n1", "nightly", "Succeeded", -9)
	fired("n2-last", "nightly", "Failed", -8)
	fired("n3-cancelled", "nightly", "Cancelled", -7)
	fired("g1", "schedule-gone", "Succeeded", -9)

	a := w.assignment("a")
	w.plan("p", a, -20, w.run("of-plan", w.at(-5), nil))
	w.applied("p", w.run("of-apply", w.at(-5), nil))
	w.rollout("ro", a, "p", string(resource.RolloutPaused), -5, "pending")
	w.run("of-rollout", w.at(-5), row{"owner_kind": resource.RolloutOwnerKind, "owner_id": "ro"})
	w.workflowRun("wr", string(resource.WorkflowRunPaused), -5)
	w.run("of-workflow", w.at(-5), row{"owner_kind": resource.WorkflowRunOwnerKind, "owner_id": "wr"})

	if got := w.sweep(2, resource.WorkRuns); got.Operations != 6 || got.Total() != 6 {
		t.Errorf("deleted %+v, want 6 runs", got)
	}
	w.wantLeft("operations", "at-cutoff", "new", "running", "waiting", "retry", "n2-last", "n3-cancelled",
		"of-plan", "of-apply", "of-rollout", "of-workflow")
	w.wantNoLooseEnds()
	if got := w.sweep(2, resource.WorkRuns); got.Total() != 0 {
		t.Errorf("a second sweep deleted %+v", got)
	}
}

// One event per workspace and batch says how much went and up to when, and the
// chain still verifies. A batch that cannot be audited deletes nothing.
func testWorkRetentionAudit(t *testing.T, f *fixture) {
	ctx := context.Background()
	one, two := newOldWork(t, f, "audit-one"), newOldWork(t, f, "audit-two")
	two.cutoff = one.cutoff
	for i := range 3 {
		one.run(fmt.Sprintf("one-%d", i), one.at(-5), nil)
	}
	two.run("two-0", two.at(-5), nil)
	deleter := f.stores.ResourceHosts.(resource.WorkDeleter)

	installAuditFailure(t, f, domain.AuditTargetOperation)
	if got, err := deleter.DeleteFinishedWork(ctx, resource.WorkRuns, one.cutoff, resource.WorkCursor{}, 10); err == nil || got.Total() != 0 || got.Next != (resource.WorkCursor{}) {
		t.Fatalf("without its audit event = %+v, %v", got, err)
	}
	one.wantLeft("operations", "one-0", "one-1", "one-2")
	dropAuditFailure(t, f, domain.AuditTargetOperation)

	got, err := deleter.DeleteFinishedWork(ctx, resource.WorkRuns, one.cutoff, resource.WorkCursor{}, 10)
	if err != nil || got.Operations != 4 || !got.Done {
		t.Fatalf("one batch = %+v, %v", got, err)
	}
	for ws, want := range map[domain.WorkspaceID]string{one.ws: "3", two.ws: "1"} {
		events, err := f.stores.Audit.ListAuditEvents(ctx, ws, domain.AuditFilter{Action: domain.AuditWorkDeleted})
		if err != nil || len(events) != 1 || events[0].Details["operations"] != want ||
			events[0].Details["kind"] != string(resource.WorkRuns) || events[0].Details["cutoff"] != one.at(0) {
			t.Errorf("events of workspace %d = %+v, %v", ws, events, err)
		}
		if v, err := f.stores.Audit.VerifyAuditChain(ctx, ws); err != nil || !v.Valid {
			t.Errorf("chain of workspace %d = %+v, %v", ws, v, err)
		}
	}
	// Nothing to delete, nothing to say.
	one.sweep(10, resource.WorkRuns)
	if events, err := f.stores.Audit.ListAuditEvents(ctx, one.ws, domain.AuditFilter{Action: domain.AuditWorkDeleted}); err != nil || len(events) != 1 {
		t.Errorf("events after an empty sweep = %d, %v", len(events), err)
	}
	for name, call := range map[string]func() error{
		"no cutoff": func() error {
			_, err := deleter.DeleteFinishedWork(ctx, resource.WorkRuns, time.Time{}, resource.WorkCursor{}, 1)
			return err
		},
		"no limit": func() error {
			_, err := deleter.DeleteFinishedWork(ctx, resource.WorkRuns, one.cutoff, resource.WorkCursor{}, 0)
			return err
		},
		"unknown kind": func() error {
			_, err := deleter.DeleteFinishedWork(ctx, "everything", one.cutoff, resource.WorkCursor{}, 1)
			return err
		},
	} {
		if call() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// New work on a plan and the deletion of that plan take turns: whichever comes
// second sees what the first did.
func testApplyOfADeletedPlan(t *testing.T, f *fixture) {
	ctx := context.Background()
	w := newOldWork(t, f, "apply-deleted")
	a := w.assignment("a0000000-0000-4000-8000-000000000001")
	plan := &resource.ConfigPlan{ID: "a0000000-0000-4000-8000-000000000002", WorkspaceID: w.ws, AssignmentID: resource.ID(a), AssignmentVersion: 1,
		ConfigurationID: w.cfg, Revision: 1, CreatedAt: w.cutoff.Add(-time.Hour)}
	w.plan(string(plan.ID), a, -1)
	w.sweep(1, resource.WorkPlans)
	w.wantLeft("config_plans")
	op, err := resource.NewOperation(w.ws, resource.ActorRef{UserID: 7}, resource.OperationSpec{Targets: []resource.OperationTargetSpec{{
		HostID: "a0000000-0000-4000-8000-000000000003", HostGeneration: 1, DisplayName: "h", AccessProfileID: "a0000000-0000-4000-8000-000000000004", AccessProfileRevision: 1}},
		Task: resource.ExecTask([]string{"/bin/true"}, false, 30), Concurrency: 1}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	err = f.stores.ResourceHosts.(resource.ConfigurationRepository).CreateConfigApply(ctx, plan, []*resource.Operation{op}, nil)
	if err == nil || !strings.Contains(err.Error(), resource.ErrConfigPlanNotFound.Error()) {
		t.Fatalf("apply of a deleted plan = %v, want %v", err, resource.ErrConfigPlanNotFound)
	}
	w.wantLeft("operations")

	if f.engine != "postgres" {
		return
	}
	// PostgreSQL: a plan that is being applied now is left for a later pass.
	w.plan("p-held", a, -1)
	tx, err := f.stores.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE config_assignments SET resource_version=resource_version WHERE id=$1`, a); err != nil {
		t.Fatal(err)
	}
	w.sweep(1, resource.WorkPlans)
	w.wantLeft("config_plans", "p-held")
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	w.sweep(1, resource.WorkPlans)
	w.wantLeft("config_plans")
}

// Finding old work must not read the work that is kept.
func testWorkRetentionPlans(t *testing.T, f *fixture) {
	ws := f.newWorkspace(t, "retention-plans")
	seedHistory(t, f, ws, 3000)
	db := f.raw(t)
	cutoff := time.Now().Add(-96 * time.Hour).UTC().Format(time.RFC3339Nano)
	for kind, index := range map[resource.WorkKind]string{
		resource.WorkRuns:         "idx_operations_finished",
		resource.WorkPlans:        "config_plans_created",
		resource.WorkPlanHistory:  "config_plan_history_created",
		resource.WorkQuietChecks:  "config_reconciliations_quiet",
		resource.WorkWorkflowRuns: "workflow_runs_ended",
	} {
		// Small tables are scanned whatever indexes they have.
		if _, err := db.ExecContext(context.Background(), f.pick(`SELECT 1`, `SET enable_seqscan = off`)); err != nil {
			t.Fatal(err)
		}
		plan := explain(t, f, db, resources.OldWorkQueries[kind], cutoff, "", "", 100)
		if !strings.Contains(plan, index) {
			t.Errorf("%s does not use %s on %s:\n%s", kind, index, f.engine, plan)
		}
	}
}

func testConfigFindings(t *testing.T, f *fixture) {
	ctx := context.Background()
	w := newOldWork(t, f, "findings")
	findings := f.stores.ResourceHosts.(resource.ConfigFindingRepository)
	a := w.assignment("a")
	for _, id := range []string{"ended", "running", "ancient", "marked"} {
		started := -5.0
		if id == "ancient" {
			started = -50
		}
		w.check(id, a, resource.FindingFound, started, started+1)
		body := fmt.Sprintf(`{"id":%q,"workspaceId":%d,"planId":"plan-%s"}`, id, w.ws, id)
		w.exec(`UPDATE config_reconciliations SET body=?, finding=?, ended_at='' WHERE id=?`, body, map[bool]string{true: "found"}[id == "marked"], id)
	}
	w.exec(`UPDATE operations SET finished_at=NULL, state='Running' WHERE id='run-running'`)
	list, err := findings.ListConfigChecksToSettle(ctx, w.ws, w.cutoff.Add(-24*time.Hour), 10)
	if err != nil || len(list) != 1 || list[0].ID != "ended" || list[0].PlanID != "plan-ended" {
		t.Fatalf("to settle = %+v, %v", list, err)
	}
	if err := findings.RecordConfigFinding(ctx, w.ws, "ended", "perfect"); err == nil {
		t.Fatal("an unknown finding was stored")
	}
	// A running check, one of another workspace and one already marked keep
	// what they have.
	for id, ws := range map[resource.ID]domain.WorkspaceID{"ended": w.ws, "running": w.ws, "marked": w.ws, "ancient": w.ws + 1} {
		if err := findings.RecordConfigFinding(ctx, ws, id, resource.FindingClean); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := f.stores.DB.QueryContext(ctx, `SELECT id,finding,ended_at FROM config_reconciliations ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var id, finding, ended string
		if err := rows.Scan(&id, &finding, &ended); err != nil {
			t.Fatal(err)
		}
		got[id] = finding + " " + ended
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"ancient": " ", "ended": "clean " + w.at(-4), "marked": "found ", "running": " "}
	if !maps.Equal(got, want) {
		t.Fatalf("findings = %v, want %v", got, want)
	}
}

// An upgrade gives old checks their plan and marks the refused ones; what the
// others found stays unknown. Only a database nobody uses yet is new.
func testUpgradeWorkRetention(t *testing.T, f *fixture) {
	ctx := context.Background()
	if value, err := f.stores.DatabaseDefault(ctx, store.DefaultRunOutputRetention); err != nil || value != "720h" {
		t.Fatalf("output retention of a new database = %q, %v", value, err)
	}
	if value, err := f.stores.DatabaseDefault(ctx, "unknown"); err != nil || value != "" {
		t.Fatalf("an unknown default = %q, %v", value, err)
	}
	w := newOldWork(t, f, "upgrade")
	a := w.assignment("a")
	w.check("observing", a, resource.FindingFound, -9, -8)
	w.check("refused", a, resource.FindingRefused, -7, -7)
	w.exec(`UPDATE config_reconciliations SET body=? WHERE id='observing'`, `{"id":"observing","planId":"plan-observing","outcome":"observing"}`)
	w.exec(`UPDATE config_reconciliations SET body=? WHERE id='refused'`, `{"id":"refused","outcome":"refused","message":"\"outcome\":\"observing\""}`)
	f.member(t, "somebody", domain.RoleOwner)
	for _, statement := range []string{`DROP TABLE database_defaults`, `DROP INDEX idx_operations_finished`, `DROP INDEX idx_operations_owner`,
		`DROP INDEX config_plans_created`, `DROP INDEX config_plan_history_created`, `DROP INDEX workflow_runs_ended`, `DROP INDEX workflow_run_plans_plan`,
		`DROP INDEX config_reconciliations_quiet`, `DROP INDEX config_reconciliations_unsettled`, `DROP INDEX config_reconciliations_plan`,
		`ALTER TABLE config_reconciliations DROP COLUMN finding`, `ALTER TABLE config_reconciliations DROP COLUMN plan_id`,
		`ALTER TABLE config_reconciliations DROP COLUMN ended_at`, `DELETE FROM schema_migrations WHERE version = 53`} {
		w.exec(statement)
	}
	upgraded, err := store.Open(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()
	if value, err := upgraded.DatabaseDefault(ctx, store.DefaultRunOutputRetention); err != nil || value != "" {
		t.Fatalf("output retention of a database in use = %q, %v", value, err)
	}
	for id, want := range map[string]string{"observing": "plan-observing||", "refused": "|refused|" + w.at(-7)} {
		var got string
		if err := upgraded.DB.QueryRowContext(ctx, `SELECT plan_id || '|' || finding || '|' || ended_at FROM config_reconciliations WHERE id='`+id+`'`).Scan(&got); err != nil || got != want {
			t.Errorf("check %s = %q, %v; want %q", id, got, err, want)
		}
	}
}
