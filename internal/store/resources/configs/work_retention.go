package configs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// Finished work is deleted after a set age (ADR-119). A batch reads candidates
// by age, then per workspace, in one transaction, locks each one, asks again
// whether it may go, and deletes it with all that belongs to it.

// workScan is how many candidates a batch reads for each thing it may delete:
// kept ones, such as runs of a plan, must not use up the batch.
const workScan = 10

// workTime ends a transaction early: how much belongs to one plan depends on
// its Hosts, and SQLite serves nobody else meanwhile. One thing is always done.
const workTime = 200 * time.Millisecond

// OldWorkQueries find the work of each kind that is older than a cutoff,
// oldest first, after a cursor. The last column is 0 for what another kind
// deletes or a rule keeps. Exported so a test can check their plans.
var OldWorkQueries = map[resource.WorkKind]string{
	resource.WorkWorkflowRuns: `SELECT r.workspace_id, r.id, r.updated_at, 1 FROM workflow_runs r
		WHERE r.state IN ('completed', 'aborted') AND r.updated_at < ? AND (r.updated_at, r.id) > (?, ?)
		ORDER BY r.updated_at, r.id LIMIT ?`,
	resource.WorkPlans: `SELECT p.workspace_id, p.id, p.created_at,
			CASE WHEN ` + planIsQuiet + ` THEN 0 ELSE 1 END FROM config_plans p
		WHERE p.created_at < ? AND (p.created_at, p.id) > (?, ?) ORDER BY p.created_at, p.id LIMIT ?`,
	resource.WorkPlanHistory: `SELECT p.workspace_id, p.id, p.created_at, 1 FROM config_plan_history p
		WHERE p.created_at < ? AND (p.created_at, p.id) > (?, ?) ORDER BY p.created_at, p.id LIMIT ?`,
	resource.WorkQuietChecks: `SELECT c.workspace_id, c.id, c.ended_at,
			CASE WHEN EXISTS ` + laterCheck + ` THEN 1 ELSE 0 END FROM config_reconciliations c
		WHERE c.finding IN ('clean', 'refused') AND c.ended_at < ? AND (c.ended_at, c.id) > (?, ?)
		ORDER BY c.ended_at, c.id LIMIT ?`,
	resource.WorkRuns: `SELECT o.workspace_id, o.id, o.finished_at, CASE WHEN
			NOT EXISTS (SELECT 1 FROM config_plan_operations l WHERE l.operation_id = o.id)
			AND NOT EXISTS (SELECT 1 FROM config_apply_operations l WHERE l.operation_id = o.id)
			AND NOT EXISTS (SELECT 1 FROM config_apply_history l WHERE l.operation_id = o.id)
			AND NOT EXISTS (SELECT 1 FROM config_rollouts r WHERE r.id = o.owner_id AND o.owner_kind = '` + resource.RolloutOwnerKind + `')
			AND NOT EXISTS (SELECT 1 FROM workflow_runs r WHERE r.id = o.owner_id AND o.owner_kind = '` + resource.WorkflowRunOwnerKind + `')
			AND (o.schedule_id = '' OR NOT EXISTS (SELECT 1 FROM schedules s WHERE s.id = o.schedule_id)
				OR EXISTS (SELECT 1 FROM operations l WHERE l.workspace_id = o.workspace_id AND l.schedule_id = o.schedule_id
					AND l.schedule_id <> '' AND l.scheduled_for > o.scheduled_for
					AND l.state IN ('Succeeded', 'PartiallySucceeded', 'Failed', 'TimedOut', 'Interrupted')))
			THEN 1 ELSE 0 END FROM operations o
		WHERE o.finished_at IS NOT NULL AND o.finished_at < ? AND (o.finished_at, o.id) > (?, ?)
		ORDER BY o.finished_at, o.id LIMIT ?`,
}

const (
	// laterCheck is a check of the same assignment that started after c and
	// has ended. Without one, c is the latest that ended, or newer than it. A
	// check without a finding, such as one from before findings were recorded,
	// has ended when no Operation of its plan is unfinished; one without a
	// known plan may still run.
	laterCheck = `(SELECT 1 FROM config_reconciliations l WHERE l.workspace_id = c.workspace_id
		AND l.assignment_id = c.assignment_id AND l.started_at > c.started_at
		AND (l.finding <> '' OR (l.plan_id <> '' AND NOT EXISTS (SELECT 1 FROM config_plan_operations lp
			JOIN operations lo ON lo.id = lp.operation_id WHERE lp.plan_id = l.plan_id AND lo.finished_at IS NULL))))`
	// planIsQuiet: p is the plan of a check that found nothing, and nothing
	// was applied from it.
	planIsQuiet = `(EXISTS (SELECT 1 FROM config_reconciliations c WHERE c.plan_id = p.id AND c.plan_id <> '' AND c.finding = 'clean')
		AND NOT EXISTS (SELECT 1 FROM config_apply_operations a WHERE a.plan_id = p.id)
		AND NOT EXISTS (SELECT 1 FROM config_rollouts r WHERE r.plan_id = p.id))`
	// young: o has not ended, or not long enough ago.
	young = `(o.finished_at IS NULL OR o.finished_at >= ?)`
	// oRan, nRan: o or n was started. An apply that was rejected, expired or
	// cancelled before that changed nothing, so it is not the latest apply.
	oRan = `(o.state <> 'Cancelled' OR o.started_at IS NOT NULL)`
	nRan = `(n.state <> 'Cancelled' OR n.started_at IS NOT NULL)`
)

type oldWork struct {
	workspaceID domain.WorkspaceID
	id, at      string
}

// DeleteFinishedWork implements resource.WorkDeleter.
func (s *Store) DeleteFinishedWork(ctx context.Context, kind resource.WorkKind, cutoff time.Time, after resource.WorkCursor, limit int) (resource.WorkDeletion, error) {
	query, known := OldWorkQueries[kind]
	if !known || cutoff.IsZero() || limit <= 0 {
		return resource.WorkDeletion{}, fmt.Errorf("%w: deleting work needs its kind, a cutoff and a positive limit", resource.ErrInvalidResource)
	}
	ctx = txn.CleanUp(ctx, s.dialect)
	before := sqldialect.Time(cutoff)
	var found []oldWork
	var total resource.WorkDeletion
	if err := s.inTx(ctx, "search for old work", func(ctx context.Context, tx *sql.Tx) (err error) {
		found, total, err = s.findOldWork(ctx, tx, query, before, after, limit)
		return err
	}); err != nil {
		return resource.WorkDeletion{Next: after}, err
	}
	byWorkspace := map[domain.WorkspaceID][]string{}
	var order []domain.WorkspaceID
	for _, work := range found {
		if _, seen := byWorkspace[work.workspaceID]; !seen {
			order = append(order, work.workspaceID)
		}
		byWorkspace[work.workspaceID] = append(byWorkspace[work.workspaceID], work.id)
	}
	left := map[string]bool{}
	for _, workspaceID := range order {
		ids := byWorkspace[workspaceID]
		deleted, handled, err := s.deleteWorkspaceWork(ctx, kind, workspaceID, ids, before)
		if err != nil {
			// What other workspaces lost is committed and counted; the batch
			// is tried again from its start.
			total.Next, total.Done = after, false
			return total, err
		}
		total.Operations += deleted.Operations
		total.Plans += deleted.Plans
		total.Checks += deleted.Checks
		total.WorkflowRuns += deleted.WorkflowRuns
		for _, id := range ids[handled:] {
			left[id] = true
		}
	}
	if len(left) > 0 {
		total.Next, total.Done = beforeFirst(found, left, after), false
	}
	return total, nil
}

// beforeFirst is the place just before the oldest thing left over. What was
// handled behind it is looked at again, which does no harm.
func beforeFirst(found []oldWork, left map[string]bool, after resource.WorkCursor) resource.WorkCursor {
	for _, work := range found {
		if left[work.id] {
			break
		}
		after = resource.WorkCursor{At: work.at, ID: work.id}
	}
	return after
}

// findOldWork returns up to limit things to delete, and where to go on.
func (s *Store) findOldWork(ctx context.Context, tx *sql.Tx, query, before string, after resource.WorkCursor, limit int) ([]oldWork, resource.WorkDeletion, error) {
	scan := limit * workScan
	rows, err := tx.QueryContext(ctx, s.bind(query), before, after.At, after.ID, scan)
	if err != nil {
		return nil, resource.WorkDeletion{}, fmt.Errorf("find old work: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "find old work") }()
	var found []oldWork
	batch := resource.WorkDeletion{Next: after}
	read := 0
	for len(found) < limit && rows.Next() {
		var work oldWork
		var may int
		if err := rows.Scan(&work.workspaceID, &work.id, &work.at, &may); err != nil {
			return nil, resource.WorkDeletion{}, fmt.Errorf("read old work: %w", err)
		}
		read++
		batch.Next = resource.WorkCursor{At: work.at, ID: work.id}
		if may == 1 {
			found = append(found, work)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, resource.WorkDeletion{}, fmt.Errorf("read old work: %w", err)
	}
	batch.Done = len(found) < limit && read < scan
	return found, batch, nil
}

// deleteWorkspaceWork returns how many of ids it handled, at least one, before
// its time was up.
func (s *Store) deleteWorkspaceWork(ctx context.Context, kind resource.WorkKind, workspaceID domain.WorkspaceID, ids []string,
	before string) (deleted resource.WorkDeletion, handled int, err error) {
	err = s.inTx(ctx, "deletion of old work", func(ctx context.Context, tx *sql.Tx) error {
		// A try that a deadlock ended deleted nothing.
		started := time.Now()
		deleted, handled = resource.WorkDeletion{}, 0
		d := workDeleter{Store: s, tx: tx, workspaceID: workspaceID, before: before, done: &deleted}
		for _, id := range ids {
			if handled > 0 && time.Since(started) > workTime {
				break
			}
			handled++
			var err error
			switch kind {
			case resource.WorkWorkflowRuns:
				err = d.workflowRun(ctx, id)
			case resource.WorkPlans:
				err = d.plan(ctx, id)
			case resource.WorkPlanHistory:
				err = d.recordedPlan(ctx, id)
			case resource.WorkQuietChecks:
				err = d.quietCheck(ctx, id)
			case resource.WorkRuns:
				err = d.remove(ctx, &deleted.Operations, `DELETE FROM operations WHERE id=? AND finished_at<?`, id, before)
			}
			if err != nil {
				return err
			}
		}
		if deleted.Total() == 0 {
			return nil
		}
		// Last, since it holds the workspace's audit chain until commit.
		return s.audit(ctx, tx, workspaceID, domain.AuditWorkDeleted, domain.AuditTargetOperation, "", map[string]string{
			"kind": string(kind), "cutoff": before, "operations": strconv.Itoa(deleted.Operations), "plans": strconv.Itoa(deleted.Plans),
			"checks": strconv.Itoa(deleted.Checks), "workflow_runs": strconv.Itoa(deleted.WorkflowRuns)})
	})
	if err != nil {
		return resource.WorkDeletion{}, 0, err
	}
	return deleted, handled, nil
}

// workDeleter deletes the things of one batch in one workspace.
type workDeleter struct {
	*Store
	tx          *sql.Tx
	workspaceID domain.WorkspaceID
	before      string
	done        *resource.WorkDeletion
}

// remove runs a DELETE and adds the rows it named to count.
func (d *workDeleter) remove(ctx context.Context, count *int, query string, args ...any) error {
	result, err := d.tx.ExecContext(ctx, d.bind(query), args...)
	if err != nil {
		return fmt.Errorf("delete old work: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count deleted work: %w", err)
	}
	*count += int(n)
	return nil
}

// holds reports whether the condition is true now.
func (d *workDeleter) holds(ctx context.Context, condition string, args ...any) (bool, error) {
	var answer int
	if err := d.tx.QueryRowContext(ctx, d.bind(`SELECT CASE WHEN `+condition+` THEN 1 ELSE 0 END`), args...).Scan(&answer); err != nil {
		return false, fmt.Errorf("check old work: %w", err)
	}
	return answer == 1, nil
}

// lock holds the row the query names until commit. It is false when the row is
// gone or somebody works with it now: the next walk finds it again. It never
// waits, so it cannot deadlock. SQLite has one writer and needs no row locks.
func (d *workDeleter) lock(ctx context.Context, query, strength, id string) (string, bool, error) {
	if d.dialect == sqldialect.PostgreSQL {
		query += ` FOR ` + strength + ` SKIP LOCKED`
	}
	var value string
	err := d.tx.QueryRowContext(ctx, d.bind(query), d.workspaceID, id).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("lock old work: %w", err)
	}
	return value, true, nil
}

// plan deletes a plan with its check, applies, rollouts and all their
// Operations, unless something of it is unfinished, too young or kept.
func (d *workDeleter) plan(ctx context.Context, id string) error {
	assignment, ok, err := d.lockPlan(ctx, id)
	if err != nil || !ok {
		return err
	}
	may, err := d.holds(ctx, `NOT EXISTS (SELECT 1 FROM config_plan_operations l JOIN operations o ON o.id = l.operation_id WHERE l.plan_id = ? AND `+young+`)
		AND NOT EXISTS (SELECT 1 FROM config_apply_operations l JOIN operations o ON o.id = l.operation_id WHERE l.plan_id = ? AND `+young+`)
		AND NOT EXISTS (SELECT 1 FROM config_rollouts r WHERE r.plan_id = ? AND (r.state NOT IN ('completed', 'aborted') OR r.updated_at >= ?
			OR EXISTS (SELECT 1 FROM config_rollout_hosts h WHERE h.rollout_id = r.id AND h.state = 'released')
			OR EXISTS (SELECT 1 FROM operations o WHERE o.owner_id = r.id AND o.owner_id <> '' AND o.owner_kind = ? AND `+young+`)))
		AND NOT EXISTS (SELECT 1 FROM workflow_run_plans w WHERE w.plan_id = ?)
		AND NOT EXISTS (SELECT 1 FROM config_reconciliations c WHERE c.plan_id = ? AND c.plan_id <> '' AND NOT EXISTS `+laterCheck+`)`,
		id, d.before, id, d.before, id, d.before, resource.RolloutOwnerKind, d.before, id, id)
	if err != nil || !may {
		return err
	}
	if latest, err := d.hasLatestApply(ctx, id, assignment); err != nil || latest {
		return err
	}
	if err := d.remove(ctx, &d.done.Operations, `DELETE FROM operations WHERE owner_kind=? AND owner_id<>'' AND owner_id IN (SELECT id FROM config_rollouts WHERE plan_id=?)`,
		resource.RolloutOwnerKind, id); err != nil {
		return err
	}
	if err := d.remove(ctx, &d.done.Operations, `DELETE FROM operations WHERE id IN (SELECT operation_id FROM config_plan_operations WHERE plan_id=?
		UNION ALL SELECT operation_id FROM config_apply_operations WHERE plan_id=?)`, id, id); err != nil {
		return err
	}
	if err := d.remove(ctx, &d.done.Checks, `DELETE FROM config_reconciliations WHERE plan_id=? AND plan_id<>''`, id); err != nil {
		return err
	}
	return d.remove(ctx, &d.done.Plans, `DELETE FROM config_plans WHERE id=?`, id)
}

// lockPlan holds a plan and its assignment. Every new plan, apply, rollout and
// workflow run updates the assignment's row first, so none starts meanwhile.
func (d *workDeleter) lockPlan(ctx context.Context, id string) (assignment string, ok bool, err error) {
	err = d.tx.QueryRowContext(ctx, d.bind(`SELECT assignment_id FROM config_plans WHERE workspace_id=? AND id=?`), d.workspaceID, id).Scan(&assignment)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read old plan: %w", err)
	}
	// This strength lets others insert rows that point to the assignment.
	if _, ok, err = d.lock(ctx, `SELECT id FROM config_assignments WHERE workspace_id=? AND id=?`, "NO KEY UPDATE", assignment); err != nil || !ok {
		return "", false, err
	}
	_, ok, err = d.lock(ctx, `SELECT id FROM config_plans WHERE workspace_id=? AND id=?`, "UPDATE", id)
	return assignment, ok, err
}

// hasLatestApply reports whether the plan holds the latest finished apply of
// its assignment. A plan without an apply that ran answers at once.
func (d *workDeleter) hasLatestApply(ctx context.Context, plan, assignment string) (bool, error) {
	var newest sql.NullString
	if err := d.tx.QueryRowContext(ctx, d.bind(`SELECT MAX(o.finished_at) FROM config_apply_operations a
		JOIN operations o ON o.id=a.operation_id WHERE a.plan_id=? AND `+oRan), plan).Scan(&newest); err != nil {
		return false, fmt.Errorf("read the applies of an old plan: %w", err)
	}
	if !newest.Valid {
		return false, nil
	}
	return d.holds(ctx, `NOT EXISTS (SELECT 1 FROM config_plans p JOIN config_apply_operations a ON a.plan_id = p.id
		JOIN operations o ON o.id = a.operation_id WHERE p.workspace_id = ? AND p.assignment_id = ? AND o.finished_at > ? AND `+oRan+`)`,
		d.workspaceID, assignment, newest.String)
}

// quietCheck deletes a check that found nothing with its plan, or a refused
// one, which has no plan.
func (d *workDeleter) quietCheck(ctx context.Context, id string) error {
	plan, ok, err := d.lock(ctx, `SELECT plan_id FROM config_reconciliations WHERE workspace_id=? AND id=?`, "UPDATE", id)
	if err != nil || !ok {
		return err
	}
	if plan == "" {
		return d.remove(ctx, &d.done.Checks, `DELETE FROM config_reconciliations WHERE id=?`, id)
	}
	quiet, err := d.holds(ctx, `EXISTS (SELECT 1 FROM config_plans p WHERE p.id = ? AND `+planIsQuiet+`)`, plan)
	if err != nil || !quiet {
		return err
	}
	return d.plan(ctx, plan)
}

// workflowRun deletes an ended workflow run with its Operations. Those that
// applied a plan stay with the plan, so that it never points to a missing one.
func (d *workDeleter) workflowRun(ctx context.Context, id string) error {
	if _, ok, err := d.lock(ctx, `SELECT id FROM workflow_runs WHERE workspace_id=? AND id=?`, "UPDATE", id); err != nil || !ok {
		return err
	}
	may, err := d.holds(ctx, `NOT EXISTS (SELECT 1 FROM operations o WHERE o.owner_id = ? AND o.owner_id <> '' AND o.owner_kind = ? AND (`+young+`
		OR EXISTS (SELECT 1 FROM config_apply_operations a JOIN config_plans p ON p.id = a.plan_id WHERE a.operation_id = o.id AND `+oRan+`
			AND NOT EXISTS (SELECT 1 FROM config_plans q JOIN config_apply_operations b ON b.plan_id = q.id JOIN operations n ON n.id = b.operation_id
				WHERE q.workspace_id = p.workspace_id AND q.assignment_id = p.assignment_id AND n.finished_at > o.finished_at AND `+nRan+`))))`,
		id, resource.WorkflowRunOwnerKind, d.before)
	if err != nil || !may {
		return err
	}
	if err := d.remove(ctx, &d.done.Operations, `DELETE FROM operations WHERE owner_id=? AND owner_id<>'' AND owner_kind=?
		AND NOT EXISTS (SELECT 1 FROM config_apply_operations a WHERE a.operation_id=operations.id)
		AND NOT EXISTS (SELECT 1 FROM config_apply_history a WHERE a.operation_id=operations.id)`, id, resource.WorkflowRunOwnerKind); err != nil {
		return err
	}
	return d.remove(ctx, &d.done.WorkflowRuns, `DELETE FROM workflow_runs WHERE id=?`, id)
}

// recordedPlan deletes an applied plan of a deleted assignment.
func (d *workDeleter) recordedPlan(ctx context.Context, id string) error {
	if _, ok, err := d.lock(ctx, `SELECT id FROM config_plan_history WHERE workspace_id=? AND id=?`, "UPDATE", id); err != nil || !ok {
		return err
	}
	may, err := d.holds(ctx, `NOT EXISTS (SELECT 1 FROM config_apply_history l JOIN operations o ON o.id = l.operation_id WHERE l.plan_id = ? AND `+young+`)
		AND NOT EXISTS (SELECT 1 FROM workflow_run_plans w WHERE w.plan_id = ?)`, id, d.before, id)
	if err != nil || !may {
		return err
	}
	if err := d.remove(ctx, &d.done.Operations, `DELETE FROM operations WHERE id IN (SELECT operation_id FROM config_apply_history WHERE plan_id=?)`, id); err != nil {
		return err
	}
	return d.remove(ctx, &d.done.Plans, `DELETE FROM config_plan_history WHERE id=?`, id)
}

// requirePlan refuses new work on a plan that retention deleted. The caller
// holds the assignment's row, which lockPlan takes too.
func (s *Store) requirePlan(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id resource.ID) error {
	var found int
	err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM config_plans WHERE workspace_id=? AND id=?`), workspaceID, string(id)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return resource.ErrConfigPlanNotFound
	}
	if err != nil {
		return fmt.Errorf("read config plan: %w", err)
	}
	return nil
}
