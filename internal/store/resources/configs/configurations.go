package configs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const (
	configurationColumns    = `id,workspace_id,name,latest_revision,created_at,created_by`
	revisionColumns         = `workspace_id,configuration_id,number,document_sealed,sha256,created_at,created_by,source,review`
	revisionListColumns     = `workspace_id,configuration_id,number,'',sha256,created_at,created_by,source,review`
	configAssignmentColumns = `id,workspace_id,name,configuration_id,revision,mode,targets,max_targets,confirm_environment,accepted_hosts,resource_version,created_at,updated_at,created_by,updated_by,updated_by_token,local_convergence,local_interval_seconds,local_window_seconds,max_batch_size`
)

// lockConfiguration holds the Configuration's row until commit, so that an
// assignment write and a delete cannot interleave.
func (s *Store) lockConfiguration(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id resource.ID) error {
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE configurations SET latest_revision=latest_revision WHERE workspace_id=? AND id=?`), workspaceID, string(id))
	if err != nil {
		return fmt.Errorf("lock configuration: %w", err)
	}
	return sqldialect.RowsAffected(result, resource.ErrConfigurationNotFound)
}

func (s *Store) CreateConfiguration(ctx context.Context, configuration *resource.Configuration, first *resource.ConfigurationRevision) error {
	if configuration == nil || first == nil || configuration.ID.Validate() != nil || configuration.WorkspaceID <= 0 ||
		first.ConfigurationID != configuration.ID || first.WorkspaceID != configuration.WorkspaceID || first.Number != 1 || configuration.LatestRevision != 1 {
		return fmt.Errorf("%w: invalid configuration", resource.ErrInvalidResource)
	}
	// Sealed before the transaction: SQLite has one writer.
	sealed, err := s.sealConfigurationRevision(ctx, first)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "configuration creation", func(ctx context.Context, tx *sql.Tx) error {
		// #nosec G202 -- configurationColumns is a constant.
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO configurations(`+configurationColumns+`) VALUES(?,?,?,?,?,?)`),
			string(configuration.ID), configuration.WorkspaceID, configuration.Name, configuration.LatestRevision,
			sqldialect.Time(configuration.CreatedAt), configuration.CreatedBy); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return resource.ErrAlreadyExists
			}
			return fmt.Errorf("insert configuration: %w", err)
		}
		if err := s.insertRevision(ctx, tx, first, sealed); err != nil {
			return err
		}
		return s.auditConfiguration(ctx, tx, domain.AuditConfigurationCreated, configuration.Name, first)
	})
}

func (s *Store) PublishConfigurationRevision(ctx context.Context, revision *resource.ConfigurationRevision) error {
	if revision == nil || revision.ConfigurationID.Validate() != nil || revision.Number < 2 {
		return fmt.Errorf("%w: invalid configuration revision", resource.ErrInvalidResource)
	}
	sealed, err := s.sealConfigurationRevision(ctx, revision)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "configuration publish", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.lockConfiguration(ctx, tx, revision.WorkspaceID, revision.ConfigurationID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE configurations SET latest_revision=? WHERE workspace_id=? AND id=? AND latest_revision=?`),
			revision.Number, revision.WorkspaceID, string(revision.ConfigurationID), revision.Number-1)
		if err != nil {
			return fmt.Errorf("update configuration: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if err := s.insertRevision(ctx, tx, revision, sealed); err != nil {
			return err
		}
		var name string
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT name FROM configurations WHERE workspace_id=? AND id=?`),
			revision.WorkspaceID, string(revision.ConfigurationID)).Scan(&name); err != nil {
			return fmt.Errorf("read configuration name: %w", err)
		}
		return s.auditConfiguration(ctx, tx, domain.AuditConfigurationPublished, name, revision)
	})
}

func configurationRevisionAAD(workspaceID domain.WorkspaceID, configurationID resource.ID, number uint64) string {
	return dataAAD(columnConfiguration, workspaceID, string(configurationID), strconv.FormatUint(number, 10))
}

func (s *Store) sealConfigurationRevision(ctx context.Context, revision *resource.ConfigurationRevision) (string, error) {
	sealed, err := s.cipher.Seal(ctx, revision.Document, configurationRevisionAAD(revision.WorkspaceID, revision.ConfigurationID, revision.Number))
	if err != nil {
		return "", fmt.Errorf("encrypt configuration revision: %w", err)
	}
	return sealed, nil
}

func (s *Store) insertRevision(ctx context.Context, tx *sql.Tx, revision *resource.ConfigurationRevision, sealed string) error {
	source, err := encodeSource(revision.Source)
	if err != nil {
		return err
	}
	review, err := encodeReview(revision.Review)
	if err != nil {
		return err
	}
	// #nosec G202 -- revisionColumns is a constant.
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO configuration_revisions(`+revisionColumns+`) VALUES(?,?,?,?,?,?,?,?,?)`),
		revision.WorkspaceID, string(revision.ConfigurationID), revision.Number, sealed, revision.SHA256,
		sqldialect.Time(revision.CreatedAt), revision.CreatedBy, source, review); err != nil {
		return fmt.Errorf("insert configuration revision: %w", err)
	}
	return nil
}

// encodeSource is the source column: empty for no source.
func encodeSource(source *resource.ConfigSource) (string, error) {
	if source == nil {
		return "", nil
	}
	if err := source.Validate(); err != nil {
		return "", err
	}
	return encodeJSON(source)
}

func decodeSource(stored string) (*resource.ConfigSource, error) {
	if stored == "" {
		return nil, nil
	}
	var source resource.ConfigSource
	if err := json.Unmarshal([]byte(stored), &source); err != nil {
		return nil, fmt.Errorf("read configuration revision source: %w", err)
	}
	return &source, nil
}

// encodeReview is the review column: empty for no review.
func encodeReview(review *resource.ConfigReview) (string, error) {
	if review == nil {
		return "", nil
	}
	if err := review.Validate(); err != nil {
		return "", err
	}
	return encodeJSON(review)
}

func decodeReview(stored string) (*resource.ConfigReview, error) {
	if stored == "" {
		return nil, nil
	}
	var review resource.ConfigReview
	if err := json.Unmarshal([]byte(stored), &review); err != nil {
		return nil, fmt.Errorf("read configuration revision review: %w", err)
	}
	return &review, nil
}

// auditConfiguration records the name, revision, digest and any source and
// review, never the document.
func (s *Store) auditConfiguration(ctx context.Context, tx *sql.Tx, action, name string, revision *resource.ConfigurationRevision) error {
	details := map[string]string{"name": name, "revision": strconv.FormatUint(revision.Number, 10), "checksum": revision.SHA256}
	if source := revision.Source; source != nil {
		details["source_commit"], details["source_path"], details["source_repository"] = source.Commit, source.Path, source.Repository
	}
	if review := revision.Review; review != nil {
		// The publisher's statement; the trail shortens long values.
		details["review_url"], details["review_approvers"] = review.URL, strings.Join(review.Approvers, ", ")
	}
	return s.audit(ctx, tx, revision.WorkspaceID, action, domain.AuditTargetConfiguration, string(revision.ConfigurationID), details)
}

func (s *Store) GetConfiguration(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.Configuration, error) {
	where, value := `workspace_id=? AND name=?`, ref
	if id, err := resource.ParseResourceID(ref); err == nil {
		where, value = `workspace_id=? AND id=?`, string(id)
	}
	found, err := s.queryConfigurations(ctx, where, workspaceID, value)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrConfigurationNotFound
	}
	return &found[0], nil
}

func (s *Store) ListConfigurations(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.Configuration, error) {
	return s.queryConfigurations(ctx, `workspace_id=? AND id>? ORDER BY id LIMIT ?`, workspaceID, string(after), resource.PageLimit(limit))
}

func (s *Store) queryConfigurations(ctx context.Context, where string, args ...any) ([]resource.Configuration, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+configurationColumns+` FROM configurations WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query configurations: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query configurations") }()
	found := []resource.Configuration{}
	for rows.Next() {
		var item resource.Configuration
		var created string
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.Name, &item.LatestRevision, &created, &item.CreatedBy); err != nil {
			return nil, fmt.Errorf("read configuration: %w", err)
		}
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate configurations: %w", err)
	}
	return found, nil
}

func (s *Store) GetConfigurationRevision(ctx context.Context, workspaceID domain.WorkspaceID, configurationID resource.ID, number uint64) (*resource.ConfigurationRevision, error) {
	found, err := s.queryRevisions(ctx, revisionColumns, `workspace_id=? AND configuration_id=? AND number=?`, workspaceID, string(configurationID), number)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrConfigurationRevisionNotFound
	}
	return &found[0], nil
}

func (s *Store) FindConfigurationRevision(ctx context.Context, workspaceID domain.WorkspaceID, configurationID resource.ID, digest string) (*resource.ConfigurationRevision, error) {
	found, err := s.queryRevisions(ctx, revisionColumns, `workspace_id=? AND configuration_id=? AND sha256=? ORDER BY number DESC LIMIT 1`,
		workspaceID, string(configurationID), digest)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrConfigurationRevisionNotFound
	}
	return &found[0], nil
}

func (s *Store) ListConfigurationRevisions(ctx context.Context, workspaceID domain.WorkspaceID, configurationID resource.ID, after uint64, limit int) ([]resource.ConfigurationRevision, error) {
	return s.queryRevisions(ctx, revisionListColumns, `workspace_id=? AND configuration_id=? AND number>? ORDER BY number LIMIT ?`,
		workspaceID, string(configurationID), after, resource.PageLimit(limit))
}

// queryRevisions reads revisions. With revisionListColumns they have no
// document, so a list opens nothing.
func (s *Store) queryRevisions(ctx context.Context, columns, where string, args ...any) ([]resource.ConfigurationRevision, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+columns+` FROM configuration_revisions WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query configuration revisions: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query configuration revisions") }()
	found := []resource.ConfigurationRevision{}
	for rows.Next() {
		var item resource.ConfigurationRevision
		var document, created, source, review string
		if err := rows.Scan(&item.WorkspaceID, &item.ConfigurationID, &item.Number, &document, &item.SHA256, &created, &item.CreatedBy, &source, &review); err != nil {
			return nil, fmt.Errorf("read configuration revision: %w", err)
		}
		if document != "" {
			if item.Document, err = s.cipher.Open(ctx, document, configurationRevisionAAD(item.WorkspaceID, item.ConfigurationID, item.Number)); err != nil {
				return nil, fmt.Errorf("open configuration revision: %w", err)
			}
		}
		if item.Source, err = decodeSource(source); err != nil {
			return nil, err
		}
		if item.Review, err = decodeReview(review); err != nil {
			return nil, err
		}
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate configuration revisions: %w", err)
	}
	return found, nil
}

func (s *Store) DeleteConfiguration(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expected uint64) error {
	return s.inTx(ctx, "configuration delete", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.lockConfiguration(ctx, tx, workspaceID, id); err != nil {
			return err
		}
		last := resource.ConfigurationRevision{WorkspaceID: workspaceID, ConfigurationID: id}
		var name string
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT c.name,r.number,r.sha256 FROM configurations c
			JOIN configuration_revisions r ON r.workspace_id=c.workspace_id AND r.configuration_id=c.id AND r.number=c.latest_revision
			WHERE c.workspace_id=? AND c.id=?`), workspaceID, string(id)).Scan(&name, &last.Number, &last.SHA256); err != nil {
			return fmt.Errorf("read configuration: %w", err)
		}
		if last.Number != expected {
			return resource.ErrConflict
		}
		var used int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM config_assignments WHERE workspace_id=? AND configuration_id=?`),
			workspaceID, string(id)).Scan(&used); err != nil {
			return fmt.Errorf("count config assignments: %w", err)
		}
		if used > 0 {
			return resource.ErrConfigurationInUse
		}
		if err := s.archiveRevisions(ctx, tx, workspaceID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM configurations WHERE workspace_id=? AND id=?`), workspaceID, string(id)); err != nil {
			return fmt.Errorf("delete configuration: %w", err)
		}
		return s.auditConfiguration(ctx, tx, domain.AuditConfigurationDeleted, name, &last)
	})
}

// assignmentValues checks an assignment's spec and encodes its JSON columns.
func assignmentValues(assignment *resource.ConfigAssignment) (targets, confirmed, accepted string, err error) {
	if assignment == nil || assignment.ID.Validate() != nil || assignment.WorkspaceID <= 0 {
		return "", "", "", fmt.Errorf("%w: invalid config assignment", resource.ErrInvalidResource)
	}
	if err = assignment.Validate(); err != nil {
		return "", "", "", err
	}
	if targets, err = encodeJSON(assignment.Targets); err != nil {
		return "", "", "", err
	}
	if confirmed, err = encodeJSON(assignment.ConfirmEnvironment); err != nil {
		return "", "", "", err
	}
	accepted, err = encodeJSON(assignment.AcceptedHosts)
	return targets, confirmed, accepted, err
}

// pinRevision locks the Configuration and requires the revision to exist.
func (s *Store) pinRevision(ctx context.Context, tx *sql.Tx, assignment *resource.ConfigAssignment) error {
	if err := s.lockConfiguration(ctx, tx, assignment.WorkspaceID, assignment.ConfigurationID); err != nil {
		return err
	}
	var found int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM configuration_revisions WHERE workspace_id=? AND configuration_id=? AND number=?`),
		assignment.WorkspaceID, string(assignment.ConfigurationID), assignment.Revision).Scan(&found); err != nil {
		return fmt.Errorf("read configuration revision: %w", err)
	}
	if found == 0 {
		return resource.ErrConfigurationRevisionNotFound
	}
	return nil
}

func (s *Store) CreateConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment) error {
	targets, confirmed, accepted, err := assignmentValues(assignment)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "config assignment creation", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.pinRevision(ctx, tx, assignment); err != nil {
			return err
		}
		// #nosec G202 -- configAssignmentColumns is a constant.
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_assignments(`+configAssignmentColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
			string(assignment.ID), assignment.WorkspaceID, assignment.Name, string(assignment.ConfigurationID), assignment.Revision,
			assignment.Mode, targets, assignment.MaxTargets, confirmed, accepted, assignment.ResourceVersion,
			sqldialect.Time(assignment.CreatedAt), sqldialect.Time(assignment.UpdatedAt), assignment.CreatedBy, assignment.UpdatedBy, assignment.UpdatedByTokenID,
			assignment.LocalConvergence, assignment.LocalIntervalSeconds, assignment.LocalWindowSeconds, assignment.MaxBatchSize); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return resource.ErrAlreadyExists
			}
			return fmt.Errorf("insert config assignment: %w", err)
		}
		return s.auditAssignment(ctx, tx, domain.AuditConfigAssignmentCreated, assignment)
	})
}

// UpdateConfigAssignment writes assignment over the one at expected and sets its
// resource version. The name and creation fields are not changed.
func (s *Store) UpdateConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, expected uint64) error {
	return s.writeAssignment(ctx, assignment, expected, nil)
}

// MoveConfigAssignment writes a promotion or a rollback.
func (s *Store) MoveConfigAssignment(ctx context.Context, assignment *resource.ConfigAssignment, expected uint64,
	move resource.ConfigAssignmentMove) error {
	return s.writeAssignment(ctx, assignment, expected, &move)
}

func (s *Store) writeAssignment(ctx context.Context, assignment *resource.ConfigAssignment, expected uint64,
	move *resource.ConfigAssignmentMove) error {
	targets, confirmed, accepted, err := assignmentValues(assignment)
	if err != nil {
		return err
	}
	var stored resource.ConfigAssignment
	err = s.inTx(ctx, "config assignment update", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.pinRevision(ctx, tx, assignment); err != nil {
			return err
		}
		current, err := s.queryAssignments(ctx, tx, `workspace_id=? AND id=?`, assignment.WorkspaceID, string(assignment.ID))
		if err != nil {
			return err
		}
		if len(current) == 0 {
			return resource.ErrConfigAssignmentNotFound
		}
		stored = *assignment
		stored.Name, stored.CreatedAt, stored.CreatedBy = current[0].Name, current[0].CreatedAt, current[0].CreatedBy
		stored.ResourceVersion = expected + 1
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_assignments SET configuration_id=?,revision=?,mode=?,targets=?,max_targets=?,
			confirm_environment=?,accepted_hosts=?,resource_version=?,updated_at=?,updated_by=?,updated_by_token=?,
			local_convergence=?,local_interval_seconds=?,local_window_seconds=?,max_batch_size=? WHERE workspace_id=? AND id=? AND resource_version=?`),
			string(stored.ConfigurationID), stored.Revision, stored.Mode, targets, stored.MaxTargets, confirmed, accepted,
			stored.ResourceVersion, sqldialect.Time(stored.UpdatedAt), stored.UpdatedBy, stored.UpdatedByTokenID,
			stored.LocalConvergence, stored.LocalIntervalSeconds, stored.LocalWindowSeconds, stored.MaxBatchSize, stored.WorkspaceID, string(stored.ID), expected)
		if err != nil {
			return fmt.Errorf("update config assignment: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if move == nil {
			return s.auditAssignment(ctx, tx, domain.AuditConfigAssignmentUpdated, &stored)
		}
		// The update holds the row, so no plan or apply can start before commit.
		if err := s.refuseUnfinishedPlan(ctx, tx, stored.WorkspaceID, stored.ID); err != nil {
			return err
		}
		if err := s.refuseUnfinishedApply(ctx, tx, &resource.ConfigPlan{WorkspaceID: stored.WorkspaceID, AssignmentID: stored.ID}); err != nil {
			return err
		}
		return s.auditMove(ctx, tx, &stored, move)
	})
	if err != nil {
		return err
	}
	*assignment = stored
	return nil
}

func (s *Store) DeleteConfigAssignment(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expected uint64) error {
	return s.inTx(ctx, "config assignment delete", func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.queryAssignments(ctx, tx, `workspace_id=? AND id=?`, workspaceID, string(id))
		if err != nil {
			return err
		}
		if len(current) == 0 {
			return resource.ErrConfigAssignmentNotFound
		}
		// Holds the row until commit, so that no apply starts between copying
		// the plans and deleting them.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_assignments SET resource_version=resource_version WHERE workspace_id=? AND id=? AND resource_version=?`),
			workspaceID, string(id), expected)
		if err != nil {
			return fmt.Errorf("lock config assignment: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if err := s.archiveAssignmentPlans(ctx, tx, workspaceID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM config_assignments WHERE workspace_id=? AND id=?`), workspaceID, string(id)); err != nil {
			return fmt.Errorf("delete config assignment: %w", err)
		}
		return s.auditAssignment(ctx, tx, domain.AuditConfigAssignmentDeleted, &current[0])
	})
}

func (s *Store) auditMove(ctx context.Context, tx *sql.Tx, assignment *resource.ConfigAssignment, move *resource.ConfigAssignmentMove) error {
	action := domain.AuditConfigAssignmentRolledBack
	details := map[string]string{
		"name": assignment.Name, "configuration_id": string(assignment.ConfigurationID),
		"from_revision": strconv.FormatUint(move.FromRevision, 10),
		"revision":      strconv.FormatUint(assignment.Revision, 10), "sha256": move.SHA256}
	if move.SourceID != "" {
		action = domain.AuditConfigAssignmentPromoted
		details["source_assignment_id"] = string(move.SourceID)
		details["source_resource_version"] = strconv.FormatUint(move.SourceVersion, 10)
	}
	return s.audit(ctx, tx, assignment.WorkspaceID, action, domain.AuditTargetAssignment, string(assignment.ID), details)
}

func (s *Store) auditAssignment(ctx context.Context, tx *sql.Tx, action string, assignment *resource.ConfigAssignment) error {
	return s.audit(ctx, tx, assignment.WorkspaceID, action, domain.AuditTargetAssignment, string(assignment.ID), map[string]string{
		"name": assignment.Name, "configuration_id": string(assignment.ConfigurationID),
		"revision": strconv.FormatUint(assignment.Revision, 10), "mode": assignment.Mode,
		"max_targets": strconv.Itoa(assignment.MaxTargets), "max_batch_size": strconv.Itoa(assignment.MaxBatchSize), "accepted_hosts": strconv.Itoa(len(assignment.AcceptedHosts)),
		"local_convergence": strconv.FormatBool(assignment.LocalConvergence)})
}

func (s *Store) GetConfigAssignment(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.ConfigAssignment, error) {
	where, value := `workspace_id=? AND name=?`, ref
	if id, err := resource.ParseResourceID(ref); err == nil {
		where, value = `workspace_id=? AND id=?`, string(id)
	}
	found, err := s.queryAssignments(ctx, s.core.Reader(ctx), where, workspaceID, value)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrConfigAssignmentNotFound
	}
	return &found[0], nil
}

func (s *Store) ListConfigAssignments(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.ConfigAssignment, error) {
	return s.queryAssignments(ctx, s.core.Reader(ctx), `workspace_id=? AND id>? ORDER BY id LIMIT ?`, workspaceID, string(after), resource.PageLimit(limit))
}

func (s *Store) queryAssignments(ctx context.Context, q rowsQueryer, where string, args ...any) ([]resource.ConfigAssignment, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := q.QueryContext(ctx, s.bind(`SELECT `+configAssignmentColumns+` FROM config_assignments WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query config assignments: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query config assignments") }()
	found := []resource.ConfigAssignment{}
	for rows.Next() {
		var item resource.ConfigAssignment
		var targets, confirmed, accepted, created, updated string
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.Name, &item.ConfigurationID, &item.Revision, &item.Mode, &targets,
			&item.MaxTargets, &confirmed, &accepted, &item.ResourceVersion, &created, &updated, &item.CreatedBy, &item.UpdatedBy, &item.UpdatedByTokenID,
			&item.LocalConvergence, &item.LocalIntervalSeconds, &item.LocalWindowSeconds, &item.MaxBatchSize); err != nil {
			return nil, fmt.Errorf("read config assignment: %w", err)
		}
		if err := decodeJSON(targets, &item.Targets); err != nil {
			return nil, err
		}
		if err := decodeJSON(confirmed, &item.ConfirmEnvironment); err != nil {
			return nil, err
		}
		if err := decodeJSON(accepted, &item.AcceptedHosts); err != nil {
			return nil, err
		}
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		if item.UpdatedAt, err = sqldialect.ParseTime(updated); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config assignments: %w", err)
	}
	return found, nil
}
