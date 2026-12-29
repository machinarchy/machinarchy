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
func (s *Store) CreateConfigRollout(ctx context.Context, plan *resource.ConfigPlan, rollout *resource.ConfigRollout) error {
	if err := rollout.Validate(); err != nil {
		return err
	}
	if plan == nil || rollout.PlanID != plan.ID || rollout.AssignmentID != plan.AssignmentID || rollout.WorkspaceID != plan.WorkspaceID {
		return fmt.Errorf("%w: a rollout is of its plan", resource.ErrInvalidResource)
	}
	if rollout.ReleasedBatch != 0 || rollout.Version != 1 || rollout.SecondApproval != nil ||
		(rollout.State != resource.RolloutRunning && rollout.State != resource.RolloutPendingApproval) {
		return fmt.Errorf("%w: a new rollout has released nothing", resource.ErrInvalidResource)
	}
	for _, host := range rollout.Hosts {
		if host.State != resource.RolloutHostPending || host.OperationID != "" {
			return fmt.Errorf("%w: a new rollout has released nothing", resource.ErrInvalidResource)
		}
	}
	environments, err := encodeJSON(rollout.ConfirmedEnvironments)
	if err != nil {
		return err
	}
	approval, err := encodeJSON(rollout.Approval)
	if err != nil {
		return err
	}
	gateDelay := -1
	if rollout.HealthGate != nil {
		gateDelay = *rollout.HealthGate.DelaySeconds
	}
	return s.inTx(ctx, "config rollout creation", func(ctx context.Context, tx *sql.Tx) error {
		// Holds the assignment's row until commit, as an apply does.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_assignments SET resource_version=resource_version WHERE workspace_id=? AND id=? AND resource_version=?`),
			plan.WorkspaceID, string(plan.AssignmentID), plan.AssignmentVersion)
		if err != nil {
			return fmt.Errorf("lock config assignment: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if err := s.requirePlan(ctx, tx, plan.WorkspaceID, plan.ID); err != nil {
			return err
		}
		if err := s.refuseUnfinishedApply(ctx, tx, plan); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_rollouts(id,workspace_id,assignment_id,plan_id,state,reason,
			batch_size,failure_threshold,released_batch,failures,total_failures,actor_user_id,actor_token_id,
			confirmed_environments,approval,created_at,updated_at,expires_at,version,canary_size,health_gate_delay,gates,
			two_stages,created_by_user_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
			string(rollout.ID), rollout.WorkspaceID, string(rollout.AssignmentID), string(rollout.PlanID), string(rollout.State), rollout.Reason,
			rollout.BatchSize, rollout.FailureThreshold, rollout.ReleasedBatch, rollout.Failures, rollout.TotalFailures,
			rollout.Actor.UserID, rollout.Actor.APITokenID, environments, approval, sqldialect.Time(rollout.CreatedAt),
			sqldialect.Time(rollout.UpdatedAt), sqldialect.Time(rollout.ExpiresAt), rollout.Version, rollout.CanarySize, gateDelay, "[]",
			boolInt(rollout.TwoStages), rollout.CreatedByUserID); err != nil {
			return fmt.Errorf("insert config rollout: %w", err)
		}
		for position, host := range rollout.Hosts {
			target, err := encodeJSON(host.Target)
			if err != nil {
				return err
			}
			items, err := encodeJSON(host.Items)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_rollout_hosts(rollout_id,position,host_id,batch,target,items,state,error_class,operation_id)
				VALUES(?,?,?,?,?,?,?,?,?)`), string(rollout.ID), position, string(host.Target.HostID), host.Batch, target, items,
				string(host.State), host.ErrorClass, string(host.OperationID)); err != nil {
				return fmt.Errorf("insert config rollout Host: %w", err)
			}
		}
		details := map[string]string{
			"rollout_id": string(rollout.ID), "plan_id": string(plan.ID), "revision": strconv.FormatUint(plan.Revision, 10),
			"hosts": strconv.Itoa(len(rollout.Hosts)), "batch_size": strconv.Itoa(rollout.BatchSize),
			"failure_threshold": strconv.Itoa(rollout.FailureThreshold), "canary_size": strconv.Itoa(rollout.CanarySize), "state": string(rollout.State)}
		if rollout.TwoStages {
			details["approval_stages"] = "2"
		}
		if gateDelay >= 0 {
			details["health_gate_delay_seconds"] = strconv.Itoa(gateDelay)
		}
		return s.audit(ctx, tx, rollout.WorkspaceID, domain.AuditConfigAssignmentRolloutCreated, domain.AuditTargetAssignment, string(rollout.AssignmentID), details)
	})
}

// GetConfigRollout reads a rollout and its Hosts in one statement, so that they
// are of the same moment.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) GetConfigRollout(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.ConfigRollout, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT r.assignment_id,r.plan_id,r.state,r.reason,r.batch_size,r.failure_threshold,
		r.released_batch,r.failures,r.total_failures,r.actor_user_id,r.actor_token_id,r.confirmed_environments,r.approval,
		r.created_at,r.updated_at,r.expires_at,r.version,r.canary_size,r.health_gate_delay,r.gates,r.two_stages,r.created_by_user_id,r.second_approval,h.batch,h.target,h.items,h.state,h.error_class,h.operation_id
		FROM config_rollouts r JOIN config_rollout_hosts h ON h.rollout_id=r.id
		WHERE r.workspace_id=? AND r.id=? ORDER BY h.position`), workspaceID, string(id))
	if err != nil {
		return nil, fmt.Errorf("read config rollout: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var rollout *resource.ConfigRollout
	for rows.Next() {
		read := resource.ConfigRollout{ID: id, WorkspaceID: workspaceID}
		var host resource.ConfigRolloutHost
		var environments, approval, created, updated, expires, gates, second, target, items string
		var gateDelay, twoStages int
		if err := rows.Scan(&read.AssignmentID, &read.PlanID, &read.State, &read.Reason, &read.BatchSize, &read.FailureThreshold,
			&read.ReleasedBatch, &read.Failures, &read.TotalFailures, &read.Actor.UserID, &read.Actor.APITokenID, &environments, &approval,
			&created, &updated, &expires, &read.Version, &read.CanarySize, &gateDelay, &gates,
			&twoStages, &read.CreatedByUserID, &second, &host.Batch, &target, &items, &host.State, &host.ErrorClass, &host.OperationID); err != nil {
			return nil, fmt.Errorf("read config rollout: %w", err)
		}
		if rollout == nil {
			if err := decodeJSON(environments, &read.ConfirmedEnvironments); err != nil {
				return nil, err
			}
			if err := decodeJSON(approval, &read.Approval); err != nil {
				return nil, err
			}
			read.TwoStages = twoStages != 0
			if err := decodeJSON(second, &read.SecondApproval); err != nil {
				return nil, err
			}
			if err := decodeJSON(gates, &read.Gates); err != nil {
				return nil, err
			}
			if len(read.Gates) == 0 {
				read.Gates = nil
			}
			if gateDelay >= 0 {
				read.HealthGate = &resource.ConfigRolloutHealthGate{DelaySeconds: &gateDelay}
			}
			if read.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
				return nil, err
			}
			if read.UpdatedAt, err = sqldialect.ParseTime(updated); err != nil {
				return nil, err
			}
			if read.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
				return nil, err
			}
			rollout = &read
		}
		if err := decodeJSON(target, &host.Target); err != nil {
			return nil, err
		}
		if err := decodeJSON(items, &host.Items); err != nil {
			return nil, err
		}
		rollout.Hosts = append(rollout.Hosts, host)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read config rollout: %w", err)
	}
	if rollout == nil {
		return nil, resource.ErrConfigRolloutNotFound
	}
	return rollout, nil
}

// ActiveConfigRolloutKeysQuery finds the rollouts that are not final and those
// with a Host still released, each through a partial index that holds no other.
// The states are written out: SQLite does not match a parameter to such an index.
const ActiveConfigRolloutKeysQuery = `SELECT r.workspace_id,r.id FROM config_rollouts r
		WHERE (r.workspace_id,r.id)>(?,?) AND r.id IN (
			SELECT id FROM config_rollouts WHERE state NOT IN ('completed','aborted')
			UNION ALL SELECT rollout_id FROM config_rollout_hosts WHERE state='released')
		ORDER BY r.workspace_id,r.id LIMIT ?`

func (s *Store) ListActiveConfigRolloutKeys(ctx context.Context, after resource.ConfigRolloutKey, limit int) ([]resource.ConfigRolloutKey, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(ActiveConfigRolloutKeysQuery), after.WorkspaceID, string(after.ID), limit)
	if err != nil {
		return nil, fmt.Errorf("list active config rollouts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var keys []resource.ConfigRolloutKey
	for rows.Next() {
		var key resource.ConfigRolloutKey
		if err := rows.Scan(&key.WorkspaceID, &key.ID); err != nil {
			return nil, fmt.Errorf("read active config rollout: %w", err)
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) CommitConfigRollout(ctx context.Context, rollout *resource.ConfigRollout, assignmentVersion uint64, operations []*resource.Operation,
	decisions ...*resource.ConfigPolicyDecision) error {
	if err := rollout.Validate(); err != nil {
		return err
	}
	// Sealed before the transaction: SQLite has one writer.
	sealed := make([]sealedOperation, len(operations))
	for i, operation := range operations {
		if operation == nil || operation.WorkspaceID != rollout.WorkspaceID ||
			operation.OwnerKind != resource.RolloutOwnerKind || operation.OwnerID != rollout.ID {
			return fmt.Errorf("%w: a rollout's Operations are its own", resource.ErrInvalidResource)
		}
		var err error
		if sealed[i], err = s.sealOperation(ctx, operation); err != nil {
			return err
		}
	}
	approval, err := encodeJSON(rollout.Approval)
	if err != nil {
		return err
	}
	second, err := encodeJSON(rollout.SecondApproval)
	if err != nil {
		return err
	}
	environments, err := encodeJSON(rollout.ConfirmedEnvironments)
	if err != nil {
		return err
	}
	gates, err := encodeJSON(rollout.Gates)
	if err != nil {
		return err
	}
	err = s.inTx(ctx, "config rollout step", func(ctx context.Context, tx *sql.Tx) error {
		var state resource.ConfigRolloutState
		var released, twoStages int
		var storedGates, storedSecond string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT state,released_batch,gates,two_stages,second_approval FROM config_rollouts WHERE workspace_id=? AND id=? AND version=?`),
			rollout.WorkspaceID, string(rollout.ID), rollout.Version).Scan(&state, &released, &storedGates, &twoStages, &storedSecond)
		if errors.Is(err, sql.ErrNoRows) {
			return resource.ErrConflict
		}
		if err != nil {
			return fmt.Errorf("read config rollout: %w", err)
		}
		before := resource.ConfigRollout{}
		if err := decodeJSON(storedGates, &before.Gates); err != nil {
			return err
		}
		if err := decodeJSON(storedSecond, &before.SecondApproval); err != nil {
			return err
		}
		secondApproved := before.SecondApproval.Released()
		// Before any write: a role change locks the members first, too.
		if rollout.State != state && rolloutTransition(state, rollout) == domain.AuditConfigAssignmentRolloutConfirmed {
			confirmed := rollout.Approval
			if rollout.SecondApproval != nil {
				confirmed = rollout.SecondApproval
			}
			if err := s.core.KeepOnlyOwner(ctx, tx, rollout.WorkspaceID, confirmed.DecidedByUserID, *confirmed.DecidedAt); err != nil {
				return err
			}
		}
		release := rollout.ReleasedBatch != released
		// The gate after the last released batch, and what it was.
		gate := rollout.Gate(rollout.ReleasedBatch)
		var gateWas resource.ConfigRolloutGateState
		if stored := before.Gate(rollout.ReleasedBatch); stored != nil {
			gateWas = stored.State
		}
		check := !release && gate != nil && gate.State == resource.RolloutGateChecking && gateWas != resource.RolloutGateChecking
		switch {
		case release && (rollout.ReleasedBatch != released+1 || state != resource.RolloutRunning):
			return resource.ErrConflict
		case release && rollout.HealthGate != nil && released > 0 &&
			(before.Gate(released) == nil || before.Gate(released).State != resource.RolloutGatePassed):
			return resource.ErrConflict
		case release && twoStages != 0 && released > 0 && !secondApproved:
			return resource.ErrConflict
		case check && state != resource.RolloutRunning:
			return resource.ErrConflict
		case check && !slices.EqualFunc(gate.OperationIDs, operations, func(id resource.ID, op *resource.Operation) bool { return id == op.ID }):
			return fmt.Errorf("%w: a gate names the Operations of its check", resource.ErrInvalidResource)
		case !release && !check && len(operations) > 0:
			return fmt.Errorf("%w: only a released batch or a gate check has Operations", resource.ErrInvalidResource)
		}
		if release || check {
			// Holds the assignment's row until commit, as an apply does.
			result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_assignments SET resource_version=resource_version WHERE workspace_id=? AND id=? AND resource_version=?`),
				rollout.WorkspaceID, string(rollout.AssignmentID), assignmentVersion)
			if err != nil {
				return fmt.Errorf("lock config assignment: %w", err)
			}
			if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
				return err
			}
		}
		// The version in the condition lets only one writer through.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_rollouts SET state=?,reason=?,released_batch=?,failures=?,total_failures=?,
			actor_user_id=?,actor_token_id=?,confirmed_environments=?,approval=?,second_approval=?,gates=?,updated_at=?,version=version+1
			WHERE workspace_id=? AND id=? AND version=?`),
			string(rollout.State), rollout.Reason, rollout.ReleasedBatch, rollout.Failures, rollout.TotalFailures,
			rollout.Actor.UserID, rollout.Actor.APITokenID, environments, approval, second, gates, sqldialect.Time(rollout.UpdatedAt),
			rollout.WorkspaceID, string(rollout.ID), rollout.Version)
		if err != nil {
			return fmt.Errorf("update config rollout: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		for _, host := range rollout.Hosts {
			if host.State == resource.RolloutHostPending {
				continue
			}
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE config_rollout_hosts SET state=?,error_class=?,operation_id=? WHERE rollout_id=? AND host_id=?`),
				string(host.State), host.ErrorClass, string(host.OperationID), string(rollout.ID), string(host.Target.HostID)); err != nil {
				return fmt.Errorf("update config rollout Host: %w", err)
			}
		}
		if err := s.lockTargets(ctx, tx, operations); err != nil {
			return err
		}
		for i, operation := range operations {
			if err := s.insertOperation(ctx, tx, operation, sealed[i]); err != nil {
				return err
			}
			if !release {
				continue // a gate's check applies nothing
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_apply_operations(operation_id,plan_id) VALUES(?,?)`),
				string(operation.ID), string(rollout.PlanID)); err != nil {
				return fmt.Errorf("insert config apply Operation: %w", err)
			}
		}
		for _, decision := range decisions {
			if err := s.insertConfigPolicyDecision(ctx, tx, decision); err != nil {
				return err
			}
		}
		audit := func(action string, details map[string]string) error {
			details["rollout_id"], details["plan_id"] = string(rollout.ID), string(rollout.PlanID)
			return s.audit(ctx, tx, rollout.WorkspaceID, action, domain.AuditTargetAssignment, string(rollout.AssignmentID), details)
		}
		if release {
			hosts, refused := 0, 0
			for _, host := range rollout.Hosts {
				if host.Batch != rollout.ReleasedBatch {
					continue
				}
				hosts++
				if host.OperationID == "" {
					refused++
				}
			}
			if err := audit(domain.AuditConfigAssignmentRolloutReleased, map[string]string{"batch": strconv.Itoa(rollout.ReleasedBatch),
				"hosts": strconv.Itoa(hosts), "refused": strconv.Itoa(refused), "operations": strconv.Itoa(len(operations))}); err != nil {
				return err
			}
		}
		if gate != nil && gate.State != gateWas {
			details := map[string]string{"batch": strconv.Itoa(gate.Batch)}
			action := ""
			switch gate.State { //nolint:exhaustive // a waiting gate records no event
			case resource.RolloutGateChecking:
				action, details["operations"] = domain.AuditConfigAssignmentRolloutGateStarted, strconv.Itoa(len(operations))
			case resource.RolloutGatePassed:
				action = domain.AuditConfigAssignmentRolloutGatePassed
			case resource.RolloutGateFailed:
				action, details["failed_hosts"] = domain.AuditConfigAssignmentRolloutGateFailed, strconv.Itoa(len(gate.FailedHosts))
			}
			if action != "" {
				if err := audit(action, details); err != nil {
					return err
				}
			}
		}
		if rollout.State == state {
			return nil
		}
		action := rolloutTransition(state, rollout)
		if action == "" {
			return nil
		}
		details := map[string]string{"reason": rollout.Reason, "released_batch": strconv.Itoa(rollout.ReleasedBatch),
			"failures": strconv.Itoa(rollout.Failures), "total_failures": strconv.Itoa(rollout.TotalFailures)}
		switch action {
		case domain.AuditConfigAssignmentRolloutApprovalRequested, domain.AuditConfigAssignmentRolloutApproved,
			domain.AuditConfigAssignmentRolloutConfirmed, domain.AuditConfigAssignmentRolloutRejected:
			stage, waited := resource.RolloutStageFirst, rollout.Approval
			if rollout.SecondApproval != nil {
				stage, waited = resource.RolloutStageSecond, rollout.SecondApproval
			}
			if waited != nil && waited.Note != "" {
				details["note"] = waited.Note
			}
			details["stage"] = strconv.Itoa(stage)
		}
		return audit(action, details)
	})
	if err != nil {
		return err
	}
	rollout.Version++
	return nil
}

// GetConfigPlanByGateOperation finds the plan of the running rollout whose
// health gate is checking with the Operation, or of the running workflow run
// whose health_check step is.
func (s *Store) GetConfigPlanByGateOperation(ctx context.Context, workspaceID domain.WorkspaceID, operationID resource.ID) (*resource.ConfigPlan, error) {
	var kind, owner string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT owner_kind,owner_id FROM operations WHERE workspace_id=? AND id=? AND owner_kind IN (?,?)`),
		workspaceID, string(operationID), resource.RolloutOwnerKind, resource.WorkflowRunOwnerKind).Scan(&kind, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrConfigPlanNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read the owner of a gate Operation: %w", err)
	}
	if kind == resource.WorkflowRunOwnerKind {
		return s.workflowCheckPlan(ctx, workspaceID, resource.ID(owner), operationID)
	}
	rollout, err := s.GetConfigRollout(ctx, workspaceID, resource.ID(owner))
	if err != nil {
		return nil, err
	}
	gate := rollout.Gate(rollout.ReleasedBatch)
	if rollout.State != resource.RolloutRunning || gate == nil || gate.State != resource.RolloutGateChecking ||
		!slices.Contains(gate.OperationIDs, operationID) {
		return nil, resource.ErrConfigPlanNotFound
	}
	return s.GetConfigPlan(ctx, workspaceID, rollout.PlanID)
}

// rolloutTransition names the audit event of a change of state.
func rolloutTransition(from resource.ConfigRolloutState, rollout *resource.ConfigRollout) string {
	// The approval a rollout in pending_approval was waiting for.
	waited := rollout.Approval
	if rollout.SecondApproval != nil {
		waited = rollout.SecondApproval
	}
	switch rollout.State {
	case resource.RolloutPendingApproval:
		return domain.AuditConfigAssignmentRolloutApprovalRequested
	case resource.RolloutRunning:
		if from == resource.RolloutPendingApproval && waited != nil && waited.Decision == resource.ApprovalConfirmed {
			return domain.AuditConfigAssignmentRolloutConfirmed
		}
		if from == resource.RolloutPendingApproval {
			return domain.AuditConfigAssignmentRolloutApproved
		}
		return domain.AuditConfigAssignmentRolloutResumed
	case resource.RolloutPaused:
		return domain.AuditConfigAssignmentRolloutPaused
	case resource.RolloutAborted:
		if from == resource.RolloutPendingApproval && waited != nil && waited.Decision == resource.ApprovalRejected {
			return domain.AuditConfigAssignmentRolloutRejected
		}
		return domain.AuditConfigAssignmentRolloutAborted
	case resource.RolloutCompleted:
		return domain.AuditConfigAssignmentRolloutCompleted
	}
	return ""
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
