package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// sealedOperation holds what is encrypted before the transaction opens.
type sealedOperation struct {
	spec, conditions, request string
}

func (s *Store) CreateOperation(ctx context.Context, operation *resource.Operation) error {
	sealed, err := s.sealOperation(ctx, operation)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "Operation creation", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.lockTargets(ctx, tx, operation); err != nil {
			return err
		}
		if err := s.insertOperation(ctx, tx, operation, sealed); err != nil {
			return err
		}
		return nil
	})
}

func (s *Store) sealOperation(ctx context.Context, operation *resource.Operation) (sealedOperation, error) {
	var none sealedOperation
	if operation == nil {
		return none, fmt.Errorf("%w: Operation is required", resource.ErrInvalidResource)
	}
	if err := operation.Validate(); err != nil {
		return none, err
	}
	specJSON, err := json.Marshal(operation.Spec)
	if err != nil {
		return none, fmt.Errorf("encode Operation spec: %w", err)
	}
	encrypted, err := s.cipher.Seal(ctx, specJSON, dataAAD(columnSpec, operation.WorkspaceID, string(operation.ID), ""))
	if err != nil {
		return none, fmt.Errorf("encrypt Operation spec: %w", err)
	}
	conditionsJSON, err := encodeJSON(operation.Status.Conditions)
	if err != nil {
		return none, err
	}
	var sealedRequest string
	if operation.IdempotencyKey != "" {
		if !resource.ValidIdempotencyKey(operation.IdempotencyKey) || len(operation.RequestFingerprint) == 0 {
			return none, fmt.Errorf("%w: an idempotency key needs its request", resource.ErrInvalidResource)
		}
		sealedRequest, err = s.cipher.Seal(ctx, operation.RequestFingerprint, dataAAD(columnRequest, operation.WorkspaceID, string(operation.ID), ""))
		if err != nil {
			return none, fmt.Errorf("encrypt Operation request: %w", err)
		}
	}
	return sealedOperation{spec: encrypted, conditions: conditionsJSON, request: sealedRequest}, nil
}

// lockTargets keeps the Hosts and then the Access Profiles of all the
// Operations as they are until tx ends. A transaction that writes several
// Operations calls it once, before the first.
func (s *Store) lockTargets(ctx context.Context, tx *sql.Tx, operations ...*resource.Operation) error {
	var hosts, profiles []resource.ID
	for _, operation := range operations {
		for _, target := range operation.Spec.Targets {
			hosts, profiles = append(hosts, target.HostID), append(profiles, target.AccessProfileID)
		}
	}
	if len(hosts) == 0 {
		return nil
	}
	workspaceID := operations[0].WorkspaceID
	if err := s.core.LockRows(ctx, tx, "managed_hosts", "SHARE", workspaceID, hosts...); err != nil {
		return err
	}
	return s.core.LockRows(ctx, tx, "access_profiles", "SHARE", workspaceID, profiles...)
}

// insertOperation writes a new Operation, its audit event and its Control
// Manager notification inside tx. The caller holds its targets (lockTargets).
func (s *Store) insertOperation(ctx context.Context, tx *sql.Tx, operation *resource.Operation, sealed sealedOperation) error {
	var err error
	if err = s.validateOperationTargets(ctx, tx, operation); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO operations (
		id, workspace_id, task_name, state, revision, actor_user_id, actor_token_id, spec_encrypted,
		cancel_asked, conditions, created_at, started_at, finished_at, idempotency_key, request_sealed, schedule_id, scheduled_for, owner_kind, owner_id, retry_of
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`), string(operation.ID), operation.WorkspaceID,
		operation.Spec.Task.Name, string(operation.Status.State), operation.Revision, operation.CreatedBy.UserID,
		operation.CreatedBy.APITokenID, sealed.spec, s.dialect.Bool(operation.Status.CancelAsked),
		sealed.conditions, sqldialect.Time(operation.CreatedAt), nullableTimeText(operation.StartedAt), nullableTimeText(operation.FinishedAt),
		operation.IdempotencyKey, sealed.request, string(operation.ScheduleID), scheduledForText(operation.ScheduledFor),
		operation.OwnerKind, string(operation.OwnerID), string(operation.Spec.RetryOf))
	if err != nil {
		if sqldialect.IsUniqueViolation(err) {
			return fmt.Errorf("%w: %w", resource.ErrConflict, err)
		}
		return fmt.Errorf("insert Operation: %w", err)
	}
	for _, target := range operation.Status.Targets {
		output, err := s.encryptTargetOutput(ctx, operation.WorkspaceID, operation.ID, target.Spec.HostID, target.Result)
		if err != nil {
			return fmt.Errorf("encrypt Operation target output: %w", err)
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO operation_targets (
			operation_id, host_id, host_generation, display_name, access_profile_id,
			access_profile_revision, state, exit_code, output, error_class
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`), string(operation.ID), string(target.Spec.HostID),
			target.Spec.HostGeneration, target.Spec.DisplayName, string(target.Spec.AccessProfileID),
			target.Spec.AccessProfileRevision, string(target.State), nullableInt(target.Result, func(r *resource.TargetResult) *int { return r.ExitCode }),
			output, targetErrorClass(target.Result))
		if err != nil {
			return fmt.Errorf("insert Operation target: %w", err)
		}
	}
	details := map[string]string{"task": operation.Spec.Task.Name}
	if operation.Status.State == resource.OperationPendingApproval {
		if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO operation_approvals (operation_id, expires_at) VALUES (?, ?)`),
			string(operation.ID), sqldialect.Time(operation.Status.Approval.ExpiresAt)); err != nil {
			return fmt.Errorf("insert Operation approval: %w", err)
		}
		details["approval"] = "required"
	}
	if from := operation.Spec.Template; from != nil {
		details["template_id"], details["template_name"] = string(from.ID), from.Name
		details["template_revision"] = strconv.FormatUint(from.Revision, 10)
	}
	// The audit trail can never be cleaned, so it says only that there is a
	// reason, not what it says.
	if operation.Spec.Reason != "" {
		details["reason"] = "given"
	}
	if operation.Spec.RetryOf != "" {
		details["retry_of"] = string(operation.Spec.RetryOf)
	}
	if operation.ScheduleID != "" {
		details["schedule_id"], details["scheduled_for"] = string(operation.ScheduleID), scheduledForText(operation.ScheduledFor)
	}
	if err := s.audit(ctx, tx, operation.WorkspaceID, domain.AuditOperationCreated,
		domain.AuditTargetOperation, string(operation.ID), details); err != nil {
		return err
	}
	eventID, err := resource.NewResourceID()
	if err != nil {
		return fmt.Errorf("generate Operation event identity: %w", err)
	}
	payload, err := json.Marshal(eventing.OperationChange{Revision: operation.Revision})
	if err != nil {
		return fmt.Errorf("encode Operation event: %w", err)
	}
	nowText := sqldialect.Time(operation.CreatedAt)
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox_events(event_id,event_type,schema_version,occurred_at,producer,workspace_id,subject_kind,subject_id,subject_generation,subject_revision,correlation_id,causation_id,actor_user_id,actor_token_id,payload,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		string(eventID), eventing.OperationCreated, 1, nowText, "machinarchy.operations", operation.WorkspaceID,
		"operation", string(operation.ID), operation.Revision, operation.Revision, "", "", operation.CreatedBy.UserID,
		nullableActorToken(operation.CreatedBy.APITokenID), string(payload), nowText)
	if err != nil {
		return fmt.Errorf("append Operation outbox event: %w", err)
	}
	if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox_deliveries(event_id,consumer_group,attempts,available_at_ns) VALUES(?,?,0,?)`),
		string(eventID), eventing.ConsumerControlManager, operation.CreatedAt.UTC().UnixNano()); err != nil {
		return fmt.Errorf("schedule Operation notification: %w", err)
	}
	return nil
}

// appendOperationFinished writes the OperationFinished event and its Control
// Manager delivery in the transaction that makes the Operation final.
func (s *Store) appendOperationFinished(ctx context.Context, tx *sql.Tx, operation *resource.Operation, ownerKind string, ownerID resource.ID) error {
	eventID, err := resource.NewResourceID()
	if err != nil {
		return fmt.Errorf("generate Operation event identity: %w", err)
	}
	payload, err := json.Marshal(eventing.OperationFinish{Revision: operation.Revision, State: string(operation.Status.State),
		OwnerKind: ownerKind, OwnerID: string(ownerID)})
	if err != nil {
		return fmt.Errorf("encode Operation event: %w", err)
	}
	at := time.Now().UTC()
	if operation.FinishedAt != nil {
		at = operation.FinishedAt.UTC()
	}
	if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox_events(event_id,event_type,schema_version,occurred_at,producer,workspace_id,subject_kind,subject_id,subject_generation,subject_revision,payload,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`),
		string(eventID), eventing.OperationFinished, 1, sqldialect.Time(at), "machinarchy.operations", operation.WorkspaceID,
		"operation", string(operation.ID), operation.Revision, operation.Revision, string(payload), sqldialect.Time(at)); err != nil {
		return fmt.Errorf("append Operation outbox event: %w", err)
	}
	if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbox_deliveries(event_id,consumer_group,attempts,available_at_ns) VALUES(?,?,0,?)`),
		string(eventID), eventing.ConsumerControlManager, at.UnixNano()); err != nil {
		return fmt.Errorf("schedule Operation owner notification: %w", err)
	}
	return nil
}

func scheduledForText(at *time.Time) string {
	if at == nil {
		return ""
	}
	return sqldialect.Time(*at)
}

func parseScheduledFor(text string) (*time.Time, error) {
	if text == "" {
		return nil, nil
	}
	at, err := sqldialect.ParseTime(text)
	if err != nil {
		return nil, err
	}
	return &at, nil
}

// FindOperationByKey implements resource.IdempotencyRepository.
func (s *Store) FindOperationByKey(ctx context.Context, workspaceID domain.WorkspaceID, userID int, key string) (resource.ID, []byte, error) {
	if workspaceID <= 0 || userID <= 0 || !resource.ValidIdempotencyKey(key) {
		return "", nil, fmt.Errorf("%w: workspace, user and key are required", resource.ErrInvalidResource)
	}
	var id, sealed string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT id, request_sealed FROM operations
		WHERE workspace_id = ? AND actor_user_id = ? AND idempotency_key = ?`), workspaceID, userID, key).Scan(&id, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, resource.ErrOperationNotFound
	}
	if err != nil {
		return "", nil, fmt.Errorf("read Operation by idempotency key: %w", err)
	}
	request, err := s.cipher.Open(ctx, sealed, dataAAD(columnRequest, workspaceID, id, ""))
	if err != nil {
		return "", nil, fmt.Errorf("decrypt Operation request: %w", err)
	}
	return resource.ID(id), request, nil
}

//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) validateOperationTargets(ctx context.Context, tx *sql.Tx, operation *resource.Operation) error {
	for _, target := range operation.Spec.Targets {
		query := `SELECT generation,desired_presence,access_profile_id FROM managed_hosts WHERE workspace_id=? AND id=?`
		if s.dialect == sqldialect.PostgreSQL {
			query += ` FOR SHARE`
		}
		var generation uint64
		var presence, profileID string
		if err := tx.QueryRowContext(ctx, s.bind(query), operation.WorkspaceID, string(target.HostID)).Scan(&generation, &presence, &profileID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return resource.ErrHostNotFound
			}
			return fmt.Errorf("read Operation target Host: %w", err)
		}
		bound := resource.ID(profileID) == target.AccessProfileID
		if operation.Spec.Task.Name == resource.TaskExecutorPrepare {
			// It logs in with another profile, named in its input, and is
			// stored only while it waits for approval.
			input, err := operation.Spec.Task.PrepareInput()
			if err != nil {
				return err
			}
			if operation.Status.State != resource.OperationPendingApproval {
				return fmt.Errorf("%w: %s needs approval", resource.ErrInvalidResource, resource.TaskExecutorPrepare)
			}
			bound = !bound && profileID != "" && input.Profile == target.AccessProfileID
		}
		if generation != target.HostGeneration || resource.DesiredPresence(presence) != resource.PresenceManaged || !bound || target.AccessProfileID == "" {
			return fmt.Errorf("%w: Operation target Host snapshot is stale or unconfigured", resource.ErrInvalidResource)
		}
		profileQuery := `SELECT current_revision FROM access_profiles WHERE workspace_id=? AND id=? AND deleted_at IS NULL`
		if s.dialect == sqldialect.PostgreSQL {
			profileQuery += ` FOR SHARE`
		}
		var current uint64
		if err := tx.QueryRowContext(ctx, s.bind(profileQuery), operation.WorkspaceID, string(target.AccessProfileID)).Scan(&current); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return resource.ErrAccessProfileNotFound
			}
			return fmt.Errorf("read Operation Access Profile head: %w", err)
		}
		if current != target.AccessProfileRevision {
			return resource.ErrConflict
		}
		var document string
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT document FROM access_profile_revisions WHERE workspace_id=? AND profile_id=? AND revision=?`),
			operation.WorkspaceID, string(target.AccessProfileID), target.AccessProfileRevision).Scan(&document); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return resource.ErrAccessProfileNotFound
			}
			return fmt.Errorf("read Operation Access Profile revision: %w", err)
		}
		var revision resource.AccessProfileRevision
		if err := json.Unmarshal([]byte(document), &revision.Spec); err != nil {
			return fmt.Errorf("decode Operation Access Profile revision: %w", err)
		}
		if !revision.Spec.Enabled {
			return resource.ErrInvalidResource
		}
	}
	return nil
}

func nullableActorToken(id int) any {
	if id <= 0 {
		return nil
	}
	return id
}

func (s *Store) ListQueuedOperations(ctx context.Context, limit int) ([]resource.OperationKey, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT workspace_id, id FROM operations WHERE state = ? ORDER BY created_at, id LIMIT ?`), string(resource.OperationQueued), limit)
	if err != nil {
		return nil, fmt.Errorf("list queued Operations: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query queued Operations") }()
	keys := make([]resource.OperationKey, 0, limit)
	for rows.Next() {
		var key resource.OperationKey
		if err := rows.Scan(&key.WorkspaceID, &key.ID); err != nil {
			return nil, fmt.Errorf("scan queued Operation key: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate queued Operation keys: %w", err)
	}
	return keys, nil
}

func (s *Store) ListActiveOperationsForHost(ctx context.Context, workspace domain.WorkspaceID, hostID resource.ID) ([]resource.OperationKey, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT o.workspace_id,o.id FROM operations o JOIN operation_targets t ON t.operation_id=o.id
		WHERE o.workspace_id=? AND t.host_id=? AND o.state IN (?,?,?,?) ORDER BY o.id`), workspace, string(hostID),
		string(resource.OperationPendingApproval), string(resource.OperationQueued), string(resource.OperationRunning), string(resource.OperationCancelRequested))
	if err != nil {
		return nil, fmt.Errorf("list active Operations for Host: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query active operations for host") }()
	keys := make([]resource.OperationKey, 0)
	for rows.Next() {
		var key resource.OperationKey
		if err = rows.Scan(&key.WorkspaceID, &key.ID); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) GetOperation(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	if workspaceID <= 0 || id.Validate() != nil {
		return nil, fmt.Errorf("%w: workspace and Operation ID are required", resource.ErrInvalidResource)
	}
	// The Operation row and its target rows are read in one read-only
	// transaction: separate reads could see the Operation still Queued and a
	// target a worker has already moved, which fails validation (a torn view).
	options := &sql.TxOptions{ReadOnly: true}
	if s.dialect == sqldialect.PostgreSQL {
		options.Isolation = sql.LevelRepeatableRead
	}
	tx, err := s.db.BeginTx(ctx, options)
	if err != nil {
		return nil, fmt.Errorf("begin Operation read: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "Operation read")
	var operation resource.Operation
	var state, encrypted, conditionsText string
	var cancelAsked bool
	var created, scheduledFor string
	var started, finished sql.NullString
	err = tx.QueryRowContext(ctx, s.bind(`SELECT id, workspace_id, state, revision,
		actor_user_id, actor_token_id, spec_encrypted, cancel_asked, conditions, created_at, started_at, finished_at, idempotency_key, schedule_id, scheduled_for, owner_kind, owner_id
		FROM operations WHERE workspace_id = ? AND id = ?`), workspaceID, string(id)).Scan(
		&operation.ID, &operation.WorkspaceID, &state, &operation.Revision,
		&operation.CreatedBy.UserID, &operation.CreatedBy.APITokenID, &encrypted, &cancelAsked, &conditionsText,
		&created, &started, &finished, &operation.IdempotencyKey, &operation.ScheduleID, &scheduledFor,
		&operation.OwnerKind, &operation.OwnerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrOperationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read Operation: %w", err)
	}
	if operation.ScheduledFor, err = parseScheduledFor(scheduledFor); err != nil {
		return nil, err
	}
	plain, err := s.cipher.Open(ctx, encrypted, dataAAD(columnSpec, workspaceID, string(id), ""))
	if err != nil {
		return nil, fmt.Errorf("decrypt Operation spec: %w", err)
	}
	if err := json.Unmarshal(plain, &operation.Spec); err != nil {
		return nil, fmt.Errorf("decode Operation spec: %w", err)
	}
	if err := decodeJSON(conditionsText, &operation.Status.Conditions); err != nil {
		return nil, err
	}
	operation.Status.State, operation.Status.CancelAsked = resource.OperationState(state), cancelAsked
	if operation.Status.Approval, err = s.readApproval(ctx, tx, operation.ID); err != nil {
		return nil, err
	}
	if operation.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, fmt.Errorf("parse Operation creation time: %w", err)
	}
	if operation.StartedAt, err = sqldialect.ParseNullTime(started); err != nil {
		return nil, err
	}
	if operation.FinishedAt, err = sqldialect.ParseNullTime(finished); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT host_id, host_generation, display_name,
		access_profile_id, access_profile_revision, state, exit_code, output, error_class, launch, live, output_expired, attempts
		FROM operation_targets WHERE operation_id = ? ORDER BY host_id`), string(id))
	if err != nil {
		return nil, fmt.Errorf("read Operation targets: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query get operation") }()
	byHost := make(map[resource.ID]resource.OperationTargetSpec, len(operation.Spec.Targets))
	for _, target := range operation.Spec.Targets {
		byHost[target.HostID] = target
	}
	targetsByHost := make(map[resource.ID]resource.OperationTarget, len(operation.Spec.Targets))
	for rows.Next() {
		var hostID, displayName, profileID, targetState, output, errorClass, launchText, liveText string
		var generation, profileRevision uint64
		var exitCode sql.NullInt64
		var expired bool
		var attempts int
		if err := rows.Scan(&hostID, &generation, &displayName, &profileID, &profileRevision, &targetState, &exitCode, &output, &errorClass, &launchText, &liveText, &expired, &attempts); err != nil {
			return nil, fmt.Errorf("scan Operation target: %w", err)
		}
		launch, live, err := s.decodeDetached(ctx, workspaceID, string(id), hostID, launchText, liveText)
		if err != nil {
			return nil, err
		}
		if output != "" {
			plainOutput, err := s.cipher.Open(ctx, output, dataAAD(columnOutput, workspaceID, string(id), hostID))
			if err != nil {
				return nil, fmt.Errorf("decrypt Operation target output: %w", err)
			}
			output = string(plainOutput)
		}
		spec, ok := byHost[resource.ID(hostID)]
		if !ok || spec.HostGeneration != generation || spec.DisplayName != displayName || spec.AccessProfileID != resource.ID(profileID) || spec.AccessProfileRevision != profileRevision {
			return nil, fmt.Errorf("stored Operation target does not match immutable spec")
		}
		target := resource.OperationTarget{Spec: spec, State: resource.TargetState(targetState), Launch: launch, Live: live, OutputExpired: expired, Attempts: attempts}
		if live != nil {
			target.Progress = live.Summary()
		}
		if exitCode.Valid || output != "" || errorClass != "" {
			target.Result = &resource.TargetResult{Output: output, ErrorClass: resource.ErrorClass(errorClass)}
			var streams storedStreams
			if json.Unmarshal([]byte(output), &streams) == nil && (streams.Stdout != "" || streams.Stderr != "") {
				target.Result.Output = ""
				target.Result.Stdout, target.Result.Stderr = streams.Stdout, streams.Stderr
				target.Result.StdoutBytes, target.Result.StderrBytes, target.Result.Truncated = streams.StdoutBytes, streams.StderrBytes, streams.Truncated
			}
			if exitCode.Valid {
				value := int(exitCode.Int64)
				target.Result.ExitCode = &value
			}
		}
		targetsByHost[spec.HostID] = target
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Operation targets: %w", err)
	}
	for _, spec := range operation.Spec.Targets {
		target, ok := targetsByHost[spec.HostID]
		if !ok {
			return nil, fmt.Errorf("stored Operation target %s is missing", spec.HostID)
		}
		operation.Status.Targets = append(operation.Status.Targets, target)
	}
	if err := operation.Validate(); err != nil {
		return nil, fmt.Errorf("stored Operation violates domain invariants: %w", err)
	}
	return &operation, nil
}

//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) UpdateOperation(ctx context.Context, operation *resource.Operation, expectedRevision uint64) error {
	if operation == nil {
		return fmt.Errorf("%w: Operation is required", resource.ErrInvalidResource)
	}
	if err := operation.Validate(); err != nil {
		return err
	}
	current, err := s.GetOperation(ctx, operation.WorkspaceID, operation.ID)
	if err != nil {
		return err
	}
	if current.Revision != expectedRevision || operation.Revision <= expectedRevision {
		return resource.ErrConflict
	}
	if !sameOperationSpec(current.Spec, operation.Spec) {
		return fmt.Errorf("%w: Operation spec and targets are immutable", resource.ErrInvalidResource)
	}
	conditionsJSON, err := encodeJSON(operation.Status.Conditions)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "Operation update", func(ctx context.Context, tx *sql.Tx) error {
		if fence, ok := resource.LeaseFenceFromContext(ctx); ok {
			if err := s.verifyLeaseFence(ctx, tx, fence, operation.WorkspaceID, operation.ID); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE operations SET state = ?, revision = ?, cancel_asked = ?, conditions = ?, started_at = ?, finished_at = ?
		WHERE workspace_id = ? AND id = ? AND revision = ?`), string(operation.Status.State), operation.Revision,
			s.dialect.Bool(operation.Status.CancelAsked), conditionsJSON, nullableTimeText(operation.StartedAt), nullableTimeText(operation.FinishedAt),
			operation.WorkspaceID, string(operation.ID), expectedRevision)
		if err != nil {
			return fmt.Errorf("update Operation: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		stored := make(map[resource.ID]resource.OperationTarget, len(current.Status.Targets))
		for _, target := range current.Status.Targets {
			stored[target.Spec.HostID] = target
		}
		for _, target := range operation.Status.Targets {
			before := stored[target.Spec.HostID]
			if before.State == target.State && reflect.DeepEqual(before.Result, target.Result) {
				continue // unchanged: no write, no re-encryption (AUDIT Q-03)
			}
			// Targets only move forward. A caller holding an older view (for example
			// a cancellation racing a target completion recorded through
			// UpdateOperationTarget) must not move a target back or overwrite a
			// terminal result (AUDIT Q-02); it gets a conflict and reloads.
			if resource.TargetProgress(target.State) <= resource.TargetProgress(before.State) {
				return resource.ErrConflict
			}
			output, err := s.encryptTargetOutput(ctx, operation.WorkspaceID, operation.ID, target.Spec.HostID, target.Result)
			if err != nil {
				return fmt.Errorf("encrypt Operation target output: %w", err)
			}
			result, err := tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET state = ?, exit_code = ?, output = ?, error_class = ?
			WHERE operation_id = ? AND host_id = ? AND state = ?`), string(target.State), nullableInt(target.Result, func(r *resource.TargetResult) *int { return r.ExitCode }),
				output, targetErrorClass(target.Result), string(operation.ID), string(target.Spec.HostID), string(before.State))
			if err != nil {
				return fmt.Errorf("update Operation target: %w", err)
			}
			if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
				return err
			}
		}
		// The revision check above makes this the one write that finishes it.
		if operation.IsTerminal() && !current.IsTerminal() {
			if err := s.appendOperationFinished(ctx, tx, operation, current.OwnerKind, current.OwnerID); err != nil {
				return err
			}
		}
		// Audited: a cancel request (an intent) and the final outcome. Starting
		// is system progress and is not (AUDIT/20 F20-05).
		if operation.Status.State == resource.OperationCancelRequested || operation.IsTerminal() {
			if err := s.audit(ctx, tx, operation.WorkspaceID, domain.AuditOperationUpdated, domain.AuditTargetOperation,
				string(operation.ID), map[string]string{"state": string(operation.Status.State)}); err != nil {
				return err
			}
		}
		return nil
	})
}
