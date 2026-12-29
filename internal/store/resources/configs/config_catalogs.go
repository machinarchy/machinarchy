package configs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const catalogColumns = `workspace_id,assignment_id,host_id,catalog_id,agent_id,assignment_version,revision,issued_at,expires_at,interval_seconds,excluded_items,envelope_sealed,delivery,operation_id,command_expires_at,command_delivered,result_code`

func scanCatalog(row rowScanner) (*resource.ConfigCatalog, error) {
	var c resource.ConfigCatalog
	var issued, expires, excluded, envelope, commandExpires string
	var delivered int
	if err := row.Scan(&c.WorkspaceID, &c.AssignmentID, &c.HostID, &c.CatalogID, &c.AgentID, &c.AssignmentVersion, &c.Revision,
		&issued, &expires, &c.IntervalSeconds, &excluded, &envelope, &c.Delivery, &c.OperationID, &commandExpires, &delivered, &c.ResultCode); err != nil {
		return nil, err
	}
	var err error
	if c.IssuedAt, err = sqldialect.ParseTime(issued); err != nil {
		return nil, err
	}
	if c.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
		return nil, err
	}
	if err := decodeJSON(excluded, &c.ExcludedItems); err != nil {
		return nil, err
	}
	if commandExpires != "" {
		if c.CommandExpiresAt, err = sqldialect.ParseTime(commandExpires); err != nil {
			return nil, err
		}
	}
	c.Envelope, c.CommandDelivered = []byte(envelope), delivered != 0
	return &c, nil
}

// catalogAAD binds a signed catalog to its assignment and Host.
func catalogAAD(c *resource.ConfigCatalog) string {
	return dataAAD(columnCatalog, c.WorkspaceID, string(c.AssignmentID), string(c.HostID))
}

// catalogStateColumns is catalogColumns without the signed catalog, which can
// be large.
var catalogStateColumns = strings.Replace(catalogColumns, ",envelope_sealed,", ",'',", 1)

// GetConfigCatalog implements resource.ConfigCatalogRepository.
func (s *Store) GetConfigCatalog(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, hostID resource.ID) (*resource.ConfigCatalog, error) {
	return s.configCatalog(ctx, catalogColumns, workspaceID, assignmentID, hostID)
}

// GetConfigCatalogState implements resource.ConfigCatalogRepository.
func (s *Store) GetConfigCatalogState(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, hostID resource.ID) (*resource.ConfigCatalog, error) {
	return s.configCatalog(ctx, catalogStateColumns, workspaceID, assignmentID, hostID)
}

func (s *Store) configCatalog(ctx context.Context, columns string, workspaceID domain.WorkspaceID, assignmentID, hostID resource.ID) (*resource.ConfigCatalog, error) {
	// #nosec G202 -- columns is one of the two constant lists above.
	c, err := scanCatalog(s.db.QueryRowContext(ctx, s.bind(`SELECT `+columns+` FROM config_catalogs WHERE workspace_id=? AND assignment_id=? AND host_id=?`),
		workspaceID, string(assignmentID), string(hostID)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrConfigCatalogNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get config catalog: %w", err)
	}
	if len(c.Envelope) > 0 {
		if c.Envelope, err = s.cipher.Open(ctx, string(c.Envelope), catalogAAD(c)); err != nil {
			return nil, fmt.Errorf("open config catalog: %w", err)
		}
	}
	return c, nil
}

// ListConfigCatalogs implements resource.ConfigCatalogRepository.
func (s *Store) ListConfigCatalogs(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID) ([]resource.ConfigCatalog, error) {
	// #nosec G202 -- catalogStateColumns is a constant.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+catalogStateColumns+` FROM config_catalogs WHERE workspace_id=? AND assignment_id=? ORDER BY host_id`),
		workspaceID, string(assignmentID))
	if err != nil {
		return nil, fmt.Errorf("list config catalogs: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list config catalogs") }()
	found := []resource.ConfigCatalog{}
	for rows.Next() {
		c, err := scanCatalog(rows)
		if err != nil {
			return nil, fmt.Errorf("read config catalog: %w", err)
		}
		found = append(found, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config catalogs: %w", err)
	}
	return found, nil
}

// SaveConfigCatalog implements resource.ConfigCatalogRepository. The write is
// refused with ErrConflict unless its revision is higher than the stored one, and
// with ErrConfigAssignmentNotFound when the assignment is gone or changed since
// the catalog was made.
func (s *Store) SaveConfigCatalog(ctx context.Context, c *resource.ConfigCatalog, decision *resource.ConfigPolicyDecision,
	commands ...resource.AgentCommand) error {
	if c == nil || c.WorkspaceID <= 0 || c.AssignmentID.Validate() != nil || c.HostID.Validate() != nil || c.CatalogID == "" ||
		c.AgentID == "" || c.Revision < 1 || len(c.Envelope) == 0 {
		return fmt.Errorf("%w: invalid config catalog", resource.ErrInvalidResource)
	}
	for i := range commands {
		if err := validCatalogCommand(commands[i]); err != nil {
			return err
		}
	}
	excluded, err := encodeJSON(c.ExcludedItems)
	if err != nil {
		return err
	}
	commandExpires := ""
	if !c.CommandExpiresAt.IsZero() {
		commandExpires = sqldialect.Time(c.CommandExpiresAt)
	}
	sealed, err := s.cipher.Seal(ctx, c.Envelope, catalogAAD(c))
	if err != nil {
		return fmt.Errorf("encrypt config catalog: %w", err)
	}
	var queued []string
	err = s.inTx(ctx, "config catalog save", func(ctx context.Context, tx *sql.Tx) error {
		queued = queued[:0] // also when a deadlock ended a try
		// SHARE: catalogs for several Hosts go together, a change of the assignment waits.
		current, err := s.lockAssignment(ctx, tx, "SHARE", c.WorkspaceID, c.AssignmentID)
		if err != nil {
			return err
		}
		if len(current) == 0 || current[0].ResourceVersion != c.AssignmentVersion {
			return resource.ErrConfigAssignmentNotFound
		}
		// #nosec G202 -- catalogColumns is a constant.
		result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_catalogs(`+catalogColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(assignment_id,host_id) DO UPDATE SET catalog_id=excluded.catalog_id, agent_id=excluded.agent_id,
			assignment_version=excluded.assignment_version, revision=excluded.revision, issued_at=excluded.issued_at,
			expires_at=excluded.expires_at, interval_seconds=excluded.interval_seconds, excluded_items=excluded.excluded_items,
			envelope_sealed=excluded.envelope_sealed, delivery=excluded.delivery, operation_id=excluded.operation_id,
			command_expires_at=excluded.command_expires_at, command_delivered=excluded.command_delivered,
			result_code=excluded.result_code WHERE config_catalogs.revision<excluded.revision`),
			c.WorkspaceID, string(c.AssignmentID), string(c.HostID), c.CatalogID, c.AgentID, c.AssignmentVersion, c.Revision,
			sqldialect.Time(c.IssuedAt), sqldialect.Time(c.ExpiresAt), c.IntervalSeconds, excluded, sealed,
			string(c.Delivery), c.OperationID, commandExpires, 0, c.ResultCode)
		if err != nil {
			return fmt.Errorf("save config catalog: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		for i := range commands {
			gone, err := s.removalOfRevoked(ctx, tx, commands[i])
			if err != nil {
				return err
			}
			if gone {
				continue
			}
			if err := s.queueStandalone(ctx, tx, commands[i]); err != nil {
				return err
			}
			queued = append(queued, commands[i].AgentID)
		}
		return s.insertConfigPolicyDecision(ctx, tx, decision)
	})
	if err != nil {
		return err
	}
	for _, agent := range queued {
		s.agentQueued(agent)
	}
	return nil
}

func validCatalogCommand(c resource.AgentCommand) error {
	if (c.Type != resource.AgentCommandCatalogInstall && c.Type != resource.AgentCommandCatalogRemove) || c.CommandID == "" ||
		c.AgentID == "" || c.AgentOperationID == "" || len(c.Input) == 0 || !c.ExpiresAt.After(c.CreatedAt) {
		return fmt.Errorf("%w: a complete catalog command is required", resource.ErrInvalidResource)
	}
	return nil
}

// QueueConfigCatalogCommand implements resource.ConfigCatalogRepository.
func (s *Store) QueueConfigCatalogCommand(ctx context.Context, c *resource.ConfigCatalog, delivery resource.CatalogDelivery,
	command resource.AgentCommand) error {
	if err := validCatalogCommand(command); err != nil {
		return err
	}
	queued := false
	err := s.inTx(ctx, "config catalog command", func(ctx context.Context, tx *sql.Tx) error {
		// A revoked agent is asked for nothing: it stops, and with it its catalog.
		gone, err := s.removalOfRevoked(ctx, tx, command)
		if err != nil {
			return err
		}
		queued = !gone
		if gone {
			delivery = resource.CatalogRemoved
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_catalogs SET delivery=?, operation_id=?, command_expires_at=?, command_delivered=0
			WHERE workspace_id=? AND assignment_id=? AND host_id=? AND revision=? AND operation_id=?`),
			string(delivery), command.AgentOperationID, sqldialect.Time(command.ExpiresAt),
			c.WorkspaceID, string(c.AssignmentID), string(c.HostID), c.Revision, c.OperationID)
		if err != nil {
			return fmt.Errorf("update config catalog: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if gone {
			return nil
		}
		return s.queueStandalone(ctx, tx, command)
	})
	if err != nil {
		return err
	}
	if queued {
		s.agentQueued(command.AgentID)
	}
	return nil
}

// removalOfRevoked reports a catalog.remove for an agent that is revoked
// (ADR-134 §5).
func (s *Store) removalOfRevoked(ctx context.Context, tx *sql.Tx, command resource.AgentCommand) (bool, error) {
	if command.Type != resource.AgentCommandCatalogRemove {
		return false, nil
	}
	var revoked sql.NullString
	err := tx.QueryRowContext(ctx, s.bind(`SELECT revoked_at FROM agents WHERE id=?`), command.AgentID).Scan(&revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the agent of a catalog: %w", err)
	}
	return revoked.Valid, nil
}

// RecordConfigCatalogResult implements resource.ConfigCatalogRepository. A
// removal the agent refused stays removing, so it is sent again. An answer of
// an agent the Host is no longer bound to is not stored.
func (s *Store) RecordConfigCatalogResult(ctx context.Context, agentID, operationID string, succeeded bool, code string) (bool, error) {
	if agentID == "" || operationID == "" {
		return false, nil
	}
	installed, removed := resource.CatalogInstalled, resource.CatalogRemoved
	if !succeeded {
		installed, removed = resource.CatalogRefused, resource.CatalogRemoving
	}
	var stored bool
	err := s.inTx(ctx, "config catalog result", func(ctx context.Context, tx *sql.Tx) error {
		stored = false // also when a deadlock ended a try
		var workspaceID domain.WorkspaceID
		var hostID resource.ID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT workspace_id,host_id FROM config_catalogs WHERE operation_id=? AND agent_id=?`),
			operationID, agentID).Scan(&workspaceID, &hostID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find the catalog of a result: %w", err)
		}
		if current, err := s.lockHostAgent(ctx, tx, workspaceID, hostID, agentID); err != nil || !current {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE config_catalogs SET delivery = CASE WHEN delivery IN (?, ?) THEN ? ELSE ? END, result_code = ?
			WHERE operation_id = ? AND agent_id = ?`),
			string(resource.CatalogRemoving), string(resource.CatalogRemoved), string(removed), string(installed), code, operationID, agentID)
		if err != nil {
			return fmt.Errorf("store config catalog result: %w", err)
		}
		n, err := result.RowsAffected()
		stored = n > 0
		return err
	})
	if err != nil {
		return false, err
	}
	return stored, nil
}

const localRunColumns = `agent_id,operation_id,workspace_id,assignment_id,host_id,catalog_revision,status,code,items,dropped_results,catalog_suspended,completed_at,received_at`

// RecordConfigLocalRun implements resource.ConfigCatalogRepository.
func (s *Store) RecordConfigLocalRun(ctx context.Context, run *resource.ConfigLocalRun) (bool, error) {
	if run == nil || run.AgentID == "" || run.OperationID == "" || run.CatalogID == "" || run.CatalogRevision < 1 || run.Status == "" ||
		run.CompletedAt.IsZero() || run.ReceivedAt.IsZero() {
		return false, fmt.Errorf("%w: invalid config local run", resource.ErrInvalidResource)
	}
	items, err := encodeJSON(run.Items)
	if err != nil {
		return false, err
	}
	suspended := 0
	if run.CatalogSuspended {
		suspended = 1
	}
	var stored bool
	err = s.inTx(ctx, "config local run", func(ctx context.Context, tx *sql.Tx) error {
		stored = false // also when a deadlock ended a try
		err := tx.QueryRowContext(ctx, s.bind(`SELECT workspace_id,assignment_id,host_id FROM config_catalogs
			WHERE catalog_id=? AND agent_id=? AND revision>=?`), run.CatalogID, run.AgentID, run.CatalogRevision).
			Scan(&run.WorkspaceID, &run.AssignmentID, &run.HostID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find the catalog of a local run: %w", err)
		}
		if current, err := s.lockHostAgent(ctx, tx, run.WorkspaceID, run.HostID, run.AgentID); err != nil || !current {
			return err
		}
		// #nosec G202 -- localRunColumns is a constant.
		result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_local_runs(`+localRunColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(agent_id,operation_id) DO NOTHING`),
			run.AgentID, run.OperationID, run.WorkspaceID, string(run.AssignmentID), string(run.HostID), run.CatalogRevision,
			run.Status, run.Code, items, run.DroppedResults, suspended, sqldialect.Time(run.CompletedAt), sqldialect.Time(run.ReceivedAt))
		if err != nil {
			return fmt.Errorf("save config local run: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		stored = true
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM config_local_runs WHERE assignment_id=? AND host_id=? AND (agent_id,operation_id) NOT IN (
				SELECT agent_id,operation_id FROM config_local_runs WHERE assignment_id=? AND host_id=?
				ORDER BY completed_at DESC, operation_id DESC LIMIT ?)`),
			string(run.AssignmentID), string(run.HostID), string(run.AssignmentID), string(run.HostID), resource.MaxLocalRunsPerHost); err != nil {
			return fmt.Errorf("drop old config local runs: %w", err)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return stored, nil
}

// LatestConfigLocalRunsQuery picks the newest run of each Host by the small
// columns first and reads the items of those runs only.
const LatestConfigLocalRunsQuery = `SELECT r.agent_id,r.operation_id,r.workspace_id,r.assignment_id,r.host_id,r.catalog_revision,r.status,r.code,
		r.items,k.dropped,r.catalog_suspended,r.completed_at,r.received_at
		FROM (SELECT agent_id,operation_id,CAST(SUM(dropped_results) OVER (PARTITION BY host_id) AS BIGINT) AS dropped,
			ROW_NUMBER() OVER (PARTITION BY host_id ORDER BY completed_at DESC, operation_id DESC) AS place
			FROM config_local_runs WHERE workspace_id=? AND assignment_id=?) k
		JOIN config_local_runs r ON r.agent_id=k.agent_id AND r.operation_id=k.operation_id
		WHERE k.place=1 ORDER BY r.host_id`

// ListLatestConfigLocalRuns implements resource.ConfigCatalogRepository.
func (s *Store) ListLatestConfigLocalRuns(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID) ([]resource.ConfigLocalRun, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(LatestConfigLocalRunsQuery), workspaceID, string(assignmentID))
	if err != nil {
		return nil, fmt.Errorf("list config local runs: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list config local runs") }()
	found := []resource.ConfigLocalRun{}
	for rows.Next() {
		var run resource.ConfigLocalRun
		var items, completed, received string
		var suspended int
		if err := rows.Scan(&run.AgentID, &run.OperationID, &run.WorkspaceID, &run.AssignmentID, &run.HostID, &run.CatalogRevision,
			&run.Status, &run.Code, &items, &run.DroppedResults, &suspended, &completed, &received); err != nil {
			return nil, fmt.Errorf("read config local run: %w", err)
		}
		if err := decodeJSON(items, &run.Items); err != nil {
			return nil, err
		}
		if run.CompletedAt, err = sqldialect.ParseTime(completed); err != nil {
			return nil, err
		}
		if run.ReceivedAt, err = sqldialect.ParseTime(received); err != nil {
			return nil, err
		}
		run.CatalogSuspended = suspended != 0
		found = append(found, run)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config local runs: %w", err)
	}
	return found, nil
}
