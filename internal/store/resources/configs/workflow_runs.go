package configs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) CreateWorkflowRun(ctx context.Context, run *resource.WorkflowRun) error {
	if err := run.Validate(); err != nil {
		return err
	}
	if run.Batch != 0 || run.Step != 0 || run.CheckAt != nil || run.Revision != 1 || len(run.Results) != 0 || len(run.StepApprovals) != 0 ||
		(run.State != resource.WorkflowRunRunning && run.State != resource.WorkflowRunPendingApproval) {
		return fmt.Errorf("%w: a new workflow run has started nothing", resource.ErrInvalidResource)
	}
	if run.IdempotencyKey != "" && (!resource.ValidIdempotencyKey(run.IdempotencyKey) || len(run.RequestFingerprint) == 0) {
		return fmt.Errorf("%w: an idempotency key needs its request", resource.ErrInvalidResource)
	}
	targets, err := encodeJSON(run.Targets)
	if err != nil {
		return err
	}
	environments, err := encodeJSON(run.ConfirmedEnvironments)
	if err != nil {
		return err
	}
	approval, err := encodeJSON(run.Approval)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "workflow run creation", func(ctx context.Context, tx *sql.Tx) error {
		// Before the run's own rows, so that it does not find itself.
		for _, plan := range run.Plans {
			if err := s.lockPlannedAssignment(ctx, tx, run.WorkspaceID, plan); err != nil {
				return err
			}
			if err := s.requirePlan(ctx, tx, run.WorkspaceID, plan.PlanID); err != nil {
				return err
			}
			if !plan.Apply {
				continue
			}
			if err := s.refuseUnfinishedApply(ctx, tx, &resource.ConfigPlan{WorkspaceID: run.WorkspaceID, AssignmentID: plan.AssignmentID}); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO workflow_runs(id,workspace_id,workflow_id,workflow_version,document_sha256,
			state,reason,batch_size,failure_threshold,targets,batch,step,failures,total_failures,actor_user_id,actor_token_id,
			confirmed_environments,approval,step_approvals,created_by_user_id,created_at,updated_at,expires_at,revision,
			idempotency_key,request)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
			string(run.ID), run.WorkspaceID, string(run.WorkflowID), run.Version, run.DocumentSHA256, string(run.State), run.Reason,
			run.BatchSize, run.FailureThreshold, targets, run.Batch, run.Step, run.Failures, run.TotalFailures,
			run.Actor.UserID, run.Actor.APITokenID, environments, approval, "[]", run.CreatedByUserID,
			sqldialect.Time(run.CreatedAt), sqldialect.Time(run.UpdatedAt), sqldialect.Time(run.ExpiresAt), run.Revision,
			run.IdempotencyKey, string(run.RequestFingerprint)); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return fmt.Errorf("%w: %w", resource.ErrConflict, err)
			}
			return fmt.Errorf("insert workflow run: %w", err)
		}
		for _, plan := range run.Plans {
			changes, err := encodeJSON(plan.Changes)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO workflow_run_plans(run_id,step_id,applies,assignment_id,assignment_version,plan_id,plan_hash,changes)
				VALUES(?,?,?,?,?,?,?,?)`), string(run.ID), plan.StepID, boolInt(plan.Apply), string(plan.AssignmentID),
				plan.AssignmentVersion, string(plan.PlanID), plan.Hash, changes); err != nil {
				return fmt.Errorf("insert workflow run plan: %w", err)
			}
		}
		for position, host := range run.Hosts {
			if host.State != resource.WorkflowHostPending {
				return fmt.Errorf("%w: a new workflow run has started nothing", resource.ErrInvalidResource)
			}
			target, err := encodeJSON(host.Target)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO workflow_run_hosts(run_id,position,host_id,batch,target,state,error_class)
				VALUES(?,?,?,?,?,?,?)`), string(run.ID), position, string(host.Target.HostID), host.Batch, target,
				string(host.State), host.ErrorClass); err != nil {
				return fmt.Errorf("insert workflow run Host: %w", err)
			}
			// The primary key refuses a Host another run holds, also one that
			// is being created at the same time.
			result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO workflow_run_claims(host_id,run_id) VALUES(?,?) ON CONFLICT(host_id) DO NOTHING`),
				string(host.Target.HostID), string(run.ID))
			if err != nil {
				return fmt.Errorf("claim a Host for a workflow run: %w", err)
			}
			if err := sqldialect.RowsAffected(result, resource.ErrWorkflowHostBusy); err != nil {
				return s.busyWorkflowHost(ctx, tx, host.Target.HostID, err)
			}
		}
		return s.audit(ctx, tx, run.WorkspaceID, domain.AuditWorkflowRunCreated, domain.AuditTargetWorkflow, string(run.WorkflowID),
			map[string]string{"run_id": string(run.ID), "version": strconv.FormatUint(run.Version, 10),
				"hosts": strconv.Itoa(len(run.Hosts)), "batch_size": strconv.Itoa(run.BatchSize),
				"failure_threshold": strconv.Itoa(run.FailureThreshold), "state": string(run.State)})
	})
}

// busyWorkflowHost adds the run that holds the Host to refused, unless that run
// has let go of it in the meantime.
func (s *Store) busyWorkflowHost(ctx context.Context, tx *sql.Tx, hostID resource.ID, refused error) error {
	if !errors.Is(refused, resource.ErrWorkflowHostBusy) {
		return refused
	}
	var id resource.ID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT run_id FROM workflow_run_claims WHERE host_id=?`), string(hostID)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return refused
	}
	if err != nil {
		return fmt.Errorf("read the workflow run of a Host: %w", err)
	}
	return &resource.WorkflowHostBusyError{RunID: id}
}

func (s *Store) FindWorkflowRunByKey(ctx context.Context, workspaceID domain.WorkspaceID, userID int, key string) (resource.ID, []byte, error) {
	if workspaceID <= 0 || userID <= 0 || !resource.ValidIdempotencyKey(key) {
		return "", nil, fmt.Errorf("%w: workspace, user and key are required", resource.ErrInvalidResource)
	}
	var id resource.ID
	var request string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT id,request FROM workflow_runs
		WHERE workspace_id=? AND created_by_user_id=? AND idempotency_key=?`), workspaceID, userID, key).Scan(&id, &request)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, resource.ErrWorkflowRunNotFound
	}
	if err != nil {
		return "", nil, fmt.Errorf("read workflow run by idempotency key: %w", err)
	}
	return id, []byte(request), nil
}

// GetWorkflowRun reads a run with its Hosts and results. It reads in one
// transaction, so that they are of the same moment.
func (s *Store) GetWorkflowRun(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.WorkflowRun, error) {
	options := &sql.TxOptions{ReadOnly: true}
	if s.dialect == sqldialect.PostgreSQL {
		options.Isolation = sql.LevelRepeatableRead
	}
	tx, err := s.db.BeginTx(ctx, options)
	if err != nil {
		return nil, fmt.Errorf("begin workflow run read: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "workflow run read")
	run := &resource.WorkflowRun{ID: id, WorkspaceID: workspaceID}
	var targets, environments, approval, stepApprovals, created, updated, expires, checkAt string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT workflow_id,workflow_version,document_sha256,state,reason,batch_size,failure_threshold,
		targets,batch,step,failures,total_failures,actor_user_id,actor_token_id,confirmed_environments,approval,step_approvals,
		created_by_user_id,created_at,updated_at,expires_at,revision,check_at,idempotency_key FROM workflow_runs WHERE workspace_id=? AND id=?`),
		workspaceID, string(id)).Scan(&run.WorkflowID, &run.Version, &run.DocumentSHA256, &run.State, &run.Reason, &run.BatchSize,
		&run.FailureThreshold, &targets, &run.Batch, &run.Step, &run.Failures, &run.TotalFailures, &run.Actor.UserID,
		&run.Actor.APITokenID, &environments, &approval, &stepApprovals, &run.CreatedByUserID, &created, &updated, &expires, &run.Revision, &checkAt, &run.IdempotencyKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrWorkflowRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read workflow run: %w", err)
	}
	for _, field := range []struct {
		text  string
		value any
	}{{targets, &run.Targets}, {environments, &run.ConfirmedEnvironments}, {approval, &run.Approval}, {stepApprovals, &run.StepApprovals}} {
		if err := decodeJSON(field.text, field.value); err != nil {
			return nil, err
		}
	}
	if len(run.StepApprovals) == 0 {
		run.StepApprovals = nil
	}
	if run.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
		return nil, err
	}
	if run.UpdatedAt, err = sqldialect.ParseTime(updated); err != nil {
		return nil, err
	}
	if run.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
		return nil, err
	}
	if checkAt != "" {
		at, err := sqldialect.ParseTime(checkAt)
		if err != nil {
			return nil, err
		}
		run.CheckAt = &at
	}
	if err := s.readWorkflowRunPlans(ctx, tx, run); err != nil {
		return nil, err
	}
	if err := s.readWorkflowRunHosts(ctx, tx, run); err != nil {
		return nil, err
	}
	if err := s.readWorkflowRunResults(ctx, tx, run); err != nil {
		return nil, err
	}
	return run, nil
}

// WorkflowRunListQuery is the query of ListWorkflowRuns; it walks
// workflow_runs_workflow.
func WorkflowRunListQuery(workspaceID domain.WorkspaceID, workflowID, after resource.ID, limit int) (string, []any) {
	query := `SELECT r.id,r.workflow_version,r.state,r.reason,r.total_failures,r.created_by_user_id,
		r.actor_user_id,r.actor_token_id,r.created_at,r.updated_at,
		(SELECT COUNT(*) FROM workflow_run_hosts h WHERE h.run_id=r.id)
		FROM workflow_runs r WHERE r.workspace_id=? AND r.workflow_id=?`
	arguments := []any{workspaceID, string(workflowID)}
	if after != "" {
		query += ` AND (r.created_at,r.id) < (SELECT created_at,id FROM workflow_runs WHERE workspace_id=? AND id=?)`
		arguments = append(arguments, workspaceID, string(after))
	}
	return query + ` ORDER BY r.created_at DESC,r.id DESC LIMIT ?`, append(arguments, limit)
}

func (s *Store) ListWorkflowRuns(ctx context.Context, workspaceID domain.WorkspaceID, workflowID, after resource.ID, limit int) ([]resource.WorkflowRunSummary, error) {
	query, arguments := WorkflowRunListQuery(workspaceID, workflowID, after, limit)
	rows, err := s.db.QueryContext(ctx, s.bind(query), arguments...)
	if err != nil {
		return nil, fmt.Errorf("list workflow runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	runs := []resource.WorkflowRunSummary{}
	for rows.Next() {
		var run resource.WorkflowRunSummary
		var created, updated string
		if err := rows.Scan(&run.ID, &run.Version, &run.State, &run.Reason, &run.TotalFailures, &run.CreatedByUserID,
			&run.Actor.UserID, &run.Actor.APITokenID, &created, &updated, &run.Hosts); err != nil {
			return nil, fmt.Errorf("read workflow run summary: %w", err)
		}
		if run.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		if run.UpdatedAt, err = sqldialect.ParseTime(updated); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// lockPlannedAssignment holds the assignment's row until commit, as an apply
// does, and requires it to be as planned.
func (s *Store) lockPlannedAssignment(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, plan resource.WorkflowRunPlan) error {
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_assignments SET resource_version=resource_version WHERE workspace_id=? AND id=? AND resource_version=?`),
		workspaceID, string(plan.AssignmentID), plan.AssignmentVersion)
	if err != nil {
		return fmt.Errorf("lock config assignment: %w", err)
	}
	return sqldialect.RowsAffected(result, resource.ErrConflict)
}

func (s *Store) readWorkflowRunPlans(ctx context.Context, tx *sql.Tx, run *resource.WorkflowRun) error {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT step_id,applies,assignment_id,assignment_version,plan_id,plan_hash,changes
		FROM workflow_run_plans WHERE run_id=? ORDER BY step_id`), string(run.ID))
	if err != nil {
		return fmt.Errorf("read workflow run plans: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var plan resource.WorkflowRunPlan
		var applies int
		var changes string
		if err := rows.Scan(&plan.StepID, &applies, &plan.AssignmentID, &plan.AssignmentVersion, &plan.PlanID, &plan.Hash, &changes); err != nil {
			return fmt.Errorf("read workflow run plan: %w", err)
		}
		plan.Apply = applies != 0
		if err := decodeJSON(changes, &plan.Changes); err != nil {
			return err
		}
		run.Plans = append(run.Plans, plan)
	}
	return rows.Err()
}

func (s *Store) readWorkflowRunHosts(ctx context.Context, tx *sql.Tx, run *resource.WorkflowRun) error {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT batch,target,state,error_class FROM workflow_run_hosts WHERE run_id=? ORDER BY position`), string(run.ID))
	if err != nil {
		return fmt.Errorf("read workflow run Hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var host resource.WorkflowRunHost
		var target string
		if err := rows.Scan(&host.Batch, &target, &host.State, &host.ErrorClass); err != nil {
			return fmt.Errorf("read workflow run Host: %w", err)
		}
		if err := decodeJSON(target, &host.Target); err != nil {
			return err
		}
		run.Hosts = append(run.Hosts, host)
	}
	return rows.Err()
}

func (s *Store) readWorkflowRunResults(ctx context.Context, tx *sql.Tx, run *resource.WorkflowRun) error {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT r.step,r.step_id,r.host_id,r.state,r.error_class,r.operation_id,r.started_at,r.due_at,r.finished_at
		FROM workflow_run_results r JOIN workflow_run_hosts h ON h.run_id=r.run_id AND h.host_id=r.host_id
		WHERE r.run_id=? ORDER BY r.step,h.position`), string(run.ID))
	if err != nil {
		return fmt.Errorf("read workflow run results: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var result resource.WorkflowStepResult
		var started, due, finished string
		if err := rows.Scan(&result.Step, &result.StepID, &result.HostID, &result.State, &result.ErrorClass, &result.OperationID,
			&started, &due, &finished); err != nil {
			return fmt.Errorf("read workflow run result: %w", err)
		}
		if result.StartedAt, err = sqldialect.ParseTime(started); err != nil {
			return err
		}
		if result.DueAt, err = sqldialect.ParseTime(due); err != nil {
			return err
		}
		if finished != "" {
			at, err := sqldialect.ParseTime(finished)
			if err != nil {
				return err
			}
			result.FinishedAt = &at
		}
		run.Results = append(run.Results, result)
	}
	return rows.Err()
}

// ActiveWorkflowRunKeysQuery finds the runs that are not final and those with a
// step still running, as ActiveConfigRolloutKeysQuery does for rollouts.
const ActiveWorkflowRunKeysQuery = `SELECT r.workspace_id,r.id FROM workflow_runs r
		WHERE (r.workspace_id,r.id)>(?,?) AND r.id IN (
			SELECT id FROM workflow_runs WHERE state NOT IN ('completed','aborted')
			UNION ALL SELECT run_id FROM workflow_run_results WHERE state='running')
		ORDER BY r.workspace_id,r.id LIMIT ?`

func (s *Store) ListActiveWorkflowRunKeys(ctx context.Context, after resource.WorkflowRunKey, limit int) ([]resource.WorkflowRunKey, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(ActiveWorkflowRunKeysQuery), after.WorkspaceID, string(after.ID), limit)
	if err != nil {
		return nil, fmt.Errorf("list active workflow runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var keys []resource.WorkflowRunKey
	for rows.Next() {
		var key resource.WorkflowRunKey
		if err := rows.Scan(&key.WorkspaceID, &key.ID); err != nil {
			return nil, fmt.Errorf("read active workflow run: %w", err)
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) CommitWorkflowRun(ctx context.Context, run *resource.WorkflowRun, operations []*resource.Operation,
	decisions ...*resource.ConfigPolicyDecision) error {
	if err := run.Validate(); err != nil {
		return err
	}
	// Sealed before the transaction: SQLite has one writer.
	sealed := make([]sealedOperation, len(operations))
	for i, operation := range operations {
		if operation == nil || operation.WorkspaceID != run.WorkspaceID ||
			operation.OwnerKind != resource.WorkflowRunOwnerKind || operation.OwnerID != run.ID {
			return fmt.Errorf("%w: a workflow run's Operations are its own", resource.ErrInvalidResource)
		}
		var err error
		if sealed[i], err = s.sealOperation(ctx, operation); err != nil {
			return err
		}
	}
	environments, err := encodeJSON(run.ConfirmedEnvironments)
	if err != nil {
		return err
	}
	approval, err := encodeJSON(run.Approval)
	if err != nil {
		return err
	}
	stepApprovals, err := encodeJSON(run.StepApprovals)
	if err != nil {
		return err
	}
	err = s.inTx(ctx, "workflow run step", func(ctx context.Context, tx *sql.Tx) error {
		var state resource.WorkflowRunState
		var batch int
		err := tx.QueryRowContext(ctx, s.bind(`SELECT state,batch FROM workflow_runs WHERE workspace_id=? AND id=? AND revision=?`),
			run.WorkspaceID, string(run.ID), run.Revision).Scan(&state, &batch)
		if errors.Is(err, sql.ErrNoRows) {
			return resource.ErrConflict
		}
		if err != nil {
			return fmt.Errorf("read workflow run: %w", err)
		}
		if len(operations) > 0 && state != resource.WorkflowRunRunning {
			return resource.ErrConflict
		}
		// Before any write: a role change locks the members first, too.
		if run.State != state && workflowRunTransition(state, run) == domain.AuditWorkflowRunConfirmed {
			confirmed := lastDecision(run)
			if err := s.core.KeepOnlyOwner(ctx, tx, run.WorkspaceID, confirmed.DecidedByUserID, *confirmed.DecidedAt); err != nil {
				return err
			}
		}
		checkAt := ""
		if run.CheckAt != nil {
			checkAt = sqldialect.Time(*run.CheckAt)
		}
		// The plan of the step each new Operation belongs to.
		plans := make([]*resource.WorkflowRunPlan, len(operations))
		for i, operation := range operations {
			j := slices.IndexFunc(run.Results, func(r resource.WorkflowStepResult) bool { return r.OperationID == operation.ID })
			if j < 0 {
				return fmt.Errorf("%w: a workflow run's Operation belongs to a step", resource.ErrInvalidResource)
			}
			if plans[i] = run.Plan(run.Results[j].StepID); plans[i] != nil {
				if err := s.lockPlannedAssignment(ctx, tx, run.WorkspaceID, *plans[i]); err != nil {
					return err
				}
			}
		}
		// The revision in the condition lets only one writer through.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE workflow_runs SET state=?,reason=?,batch=?,step=?,failures=?,total_failures=?,
			actor_user_id=?,actor_token_id=?,confirmed_environments=?,approval=?,step_approvals=?,updated_at=?,check_at=?,revision=revision+1
			WHERE workspace_id=? AND id=? AND revision=?`),
			string(run.State), run.Reason, run.Batch, run.Step, run.Failures, run.TotalFailures,
			run.Actor.UserID, run.Actor.APITokenID, environments, approval, stepApprovals, sqldialect.Time(run.UpdatedAt),
			checkAt, run.WorkspaceID, string(run.ID), run.Revision)
		if err != nil {
			return fmt.Errorf("update workflow run: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		for _, host := range run.Hosts {
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE workflow_run_hosts SET state=?,error_class=? WHERE run_id=? AND host_id=?`),
				string(host.State), host.ErrorClass, string(run.ID), string(host.Target.HostID)); err != nil {
				return fmt.Errorf("update workflow run Host: %w", err)
			}
		}
		if err := s.lockTargets(ctx, tx, operations); err != nil {
			return err
		}
		for i, operation := range operations {
			if err := s.insertOperation(ctx, tx, operation, sealed[i]); err != nil {
				return err
			}
			j := slices.IndexFunc(run.Results, func(r resource.WorkflowStepResult) bool { return r.OperationID == operation.ID })
			if run.Results[j].Compensation() {
				if err := s.audit(ctx, tx, run.WorkspaceID, domain.AuditWorkflowRunCompensationStarted, domain.AuditTargetWorkflow,
					string(run.WorkflowID), map[string]string{"run_id": string(run.ID), "batch": strconv.Itoa(run.Batch),
						"step_id": run.Results[j].StepID, "operation_id": string(operation.ID),
						"hosts": strconv.Itoa(len(operation.Spec.Targets))}); err != nil {
					return err
				}
			}
			if plans[i] == nil || !plans[i].Apply {
				continue
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_apply_operations(operation_id,plan_id) VALUES(?,?)`),
				string(operation.ID), string(plans[i].PlanID)); err != nil {
				return fmt.Errorf("insert config apply Operation: %w", err)
			}
		}
		for _, decision := range decisions {
			if err := s.insertConfigPolicyDecision(ctx, tx, decision); err != nil {
				return err
			}
		}
		for _, step := range run.Results {
			finished := ""
			if step.FinishedAt != nil {
				finished = sqldialect.Time(*step.FinishedAt)
			}
			// A stored result only moves on; its Operation never changes.
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO workflow_run_results(run_id,step,host_id,step_id,state,error_class,operation_id,started_at,due_at,finished_at)
				VALUES(?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT(run_id,step,host_id) DO UPDATE SET state=excluded.state,error_class=excluded.error_class,finished_at=excluded.finished_at`),
				string(run.ID), step.Step, string(step.HostID), step.StepID, string(step.State), step.ErrorClass, string(step.OperationID),
				sqldialect.Time(step.StartedAt), sqldialect.Time(step.DueAt), finished); err != nil {
				return fmt.Errorf("write workflow run result: %w", err)
			}
		}
		if run.State.Final() {
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM workflow_run_claims WHERE run_id=?`), string(run.ID)); err != nil {
				return fmt.Errorf("release the Hosts of a workflow run: %w", err)
			}
		}
		audit := func(action string, details map[string]string) error {
			details["run_id"] = string(run.ID)
			return s.audit(ctx, tx, run.WorkspaceID, action, domain.AuditTargetWorkflow, string(run.WorkflowID), details)
		}
		if run.Batch != batch {
			if err := audit(domain.AuditWorkflowRunBatchStarted, map[string]string{"batch": strconv.Itoa(run.Batch)}); err != nil {
				return err
			}
		}
		if run.State == state {
			return nil
		}
		details := map[string]string{"reason": run.Reason, "batch": strconv.Itoa(run.Batch),
			"failures": strconv.Itoa(run.Failures), "total_failures": strconv.Itoa(run.TotalFailures)}
		action := workflowRunTransition(state, run)
		if action == domain.AuditWorkflowRunConfirmed {
			details["note"] = lastDecision(run).Note
		}
		return audit(action, details)
	})
	if err != nil {
		return err
	}
	run.Revision++
	return nil
}

// workflowCheckPlan returns the plan a running run observes with the
// Operation, for a health_check step that has no result yet.
func (s *Store) workflowCheckPlan(ctx context.Context, workspaceID domain.WorkspaceID, runID, operationID resource.ID) (*resource.ConfigPlan, error) {
	run, err := s.GetWorkflowRun(ctx, workspaceID, runID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(run.Results, func(r resource.WorkflowStepResult) bool {
		return r.OperationID == operationID && r.State == resource.WorkflowStepRunning
	})
	if run.State != resource.WorkflowRunRunning || i < 0 {
		return nil, resource.ErrConfigPlanNotFound
	}
	plan := run.Plan(run.Results[i].StepID)
	if plan == nil || plan.Apply {
		return nil, resource.ErrConfigPlanNotFound
	}
	return s.GetConfigPlan(ctx, workspaceID, plan.PlanID)
}

// workflowRunTransition names the audit event of a change of state.
func workflowRunTransition(from resource.WorkflowRunState, run *resource.WorkflowRun) string {
	switch run.State { //nolint:exhaustive // other transitions are audited elsewhere or not at all
	case resource.WorkflowRunPendingApproval:
		return domain.AuditWorkflowRunApprovalRequested
	case resource.WorkflowRunRunning:
		if from == resource.WorkflowRunPendingApproval {
			if last := lastDecision(run); last != nil && last.Decision == resource.ApprovalConfirmed {
				return domain.AuditWorkflowRunConfirmed
			}
			return domain.AuditWorkflowRunApproved
		}
		return domain.AuditWorkflowRunResumed
	case resource.WorkflowRunPaused:
		return domain.AuditWorkflowRunPaused
	case resource.WorkflowRunCompleted:
		return domain.AuditWorkflowRunCompleted
	}
	if from == resource.WorkflowRunPendingApproval && workflowRunRejected(run) {
		return domain.AuditWorkflowRunRejected
	}
	return domain.AuditWorkflowRunAborted
}

// lastDecision is the approval of the run that was decided last.
func lastDecision(run *resource.WorkflowRun) *resource.OperationApproval {
	last := run.Approval
	for i := range run.StepApprovals {
		step := &run.StepApprovals[i].Approval
		if step.DecidedAt != nil && (last == nil || last.DecidedAt == nil || !step.DecidedAt.Before(*last.DecidedAt)) {
			last = step
		}
	}
	return last
}

func workflowRunRejected(run *resource.WorkflowRun) bool {
	if run.Approval != nil && run.Approval.Decision == resource.ApprovalRejected {
		return true
	}
	for _, step := range run.StepApprovals {
		if step.Approval.Decision == resource.ApprovalRejected {
			return true
		}
	}
	return false
}
