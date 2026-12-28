package operations

import (
	"context"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// sealedColumn is one encrypted Operation data column.
type sealedColumn struct {
	name   string // column name in the AAD
	query  string
	update string
	count  string
}

var sealedColumns = []sealedColumn{
	{
		name:   columnSpec,
		query:  `SELECT workspace_id, id, '', spec_encrypted FROM operations WHERE %s LIMIT ?`,
		update: `UPDATE operations SET spec_encrypted = ? WHERE workspace_id = ? AND id = ? AND spec_encrypted = ?`,
		count:  `SELECT COUNT(*) FROM operations WHERE %s`,
	},
	{
		name:   columnRequest,
		query:  `SELECT workspace_id, id, '', request_sealed FROM operations WHERE %s LIMIT ?`,
		update: `UPDATE operations SET request_sealed = ? WHERE workspace_id = ? AND id = ? AND request_sealed = ?`,
		count:  `SELECT COUNT(*) FROM operations WHERE %s`,
	},
	{
		name:   columnSchedule,
		query:  `SELECT workspace_id, id, '', definition_sealed FROM schedules WHERE %s LIMIT ?`,
		update: `UPDATE schedules SET definition_sealed = ? WHERE workspace_id = ? AND id = ? AND definition_sealed = ?`,
		count:  `SELECT COUNT(*) FROM schedules WHERE %s`,
	},
	{
		// The second key is the version number, bound into the AAD as a host ID is.
		name:   columnWorkflow,
		query:  `SELECT workspace_id, workflow_id, CAST(number AS TEXT), definition_sealed FROM workflow_versions WHERE %s LIMIT ?`,
		update: `UPDATE workflow_versions SET definition_sealed = ? WHERE workflow_id = ? AND number = CAST(? AS BIGINT) AND definition_sealed = ?`,
		count:  `SELECT COUNT(*) FROM workflow_versions WHERE %s`,
	},
	{
		name:   columnRunTemplate,
		query:  `SELECT workspace_id, template_id, CAST(number AS TEXT), definition_sealed FROM run_template_revisions WHERE %s LIMIT ?`,
		update: `UPDATE run_template_revisions SET definition_sealed = ? WHERE template_id = ? AND number = CAST(? AS BIGINT) AND definition_sealed = ?`,
		count:  `SELECT COUNT(*) FROM run_template_revisions WHERE %s`,
	},
	// The keys of second factors rotate with the rest, so that a finished
	// rotation leaves nothing under the old key. The second key is always empty.
	{
		name:   columnSecondFactor,
		query:  `SELECT workspace_id, CAST(user_id AS TEXT), '', key_sealed FROM second_factors WHERE %s LIMIT ?`,
		update: `UPDATE second_factors SET key_sealed = ? WHERE user_id = CAST(? AS BIGINT) AND CAST(? AS TEXT) = '' AND key_sealed = ?`,
		count:  `SELECT COUNT(*) FROM second_factors WHERE %s`,
	},
	{
		name:   columnSecondFactorSetup,
		query:  `SELECT workspace_id, CAST(user_id AS TEXT), '', key_sealed FROM second_factor_setups WHERE %s LIMIT ?`,
		update: `UPDATE second_factor_setups SET key_sealed = ? WHERE user_id = CAST(? AS BIGINT) AND CAST(? AS TEXT) = '' AND key_sealed = ?`,
		count:  `SELECT COUNT(*) FROM second_factor_setups WHERE %s`,
	},
	{
		name:   core.ColumnImport,
		query:  `SELECT workspace_id, import_id, CAST(number AS TEXT), content_sealed FROM import_numbers WHERE %s LIMIT ?`,
		update: `UPDATE import_numbers SET content_sealed = ? WHERE workspace_id = ? AND import_id = ? AND number = CAST(? AS BIGINT) AND content_sealed = ?`,
		count:  `SELECT COUNT(*) FROM import_numbers WHERE %s`,
	},
	{
		name:   core.ColumnConfiguration,
		query:  `SELECT workspace_id, configuration_id, CAST(number AS TEXT), document_sealed FROM configuration_revisions WHERE %s LIMIT ?`,
		update: `UPDATE configuration_revisions SET document_sealed = ? WHERE workspace_id = ? AND configuration_id = ? AND number = CAST(? AS BIGINT) AND document_sealed = ?`,
		count:  `SELECT COUNT(*) FROM configuration_revisions WHERE %s`,
	},
	{
		name:   core.ColumnCatalog,
		query:  `SELECT workspace_id, assignment_id, host_id, envelope_sealed FROM config_catalogs WHERE %s LIMIT ?`,
		update: `UPDATE config_catalogs SET envelope_sealed = ? WHERE assignment_id = ? AND host_id = ? AND envelope_sealed = ?`,
		count:  `SELECT COUNT(*) FROM config_catalogs WHERE %s`,
	},
	{
		name:   core.ColumnAgentInput,
		query:  `SELECT 0, agent_id, ack_id, input FROM agent_result_acks WHERE %s LIMIT ?`,
		update: `UPDATE agent_result_acks SET input = ? WHERE agent_id = ? AND ack_id = ? AND input = ?`,
		count:  `SELECT COUNT(*) FROM agent_result_acks WHERE %s`,
	},
	{
		name: columnOutput,
		query: `SELECT o.workspace_id, t.operation_id, t.host_id, t.output FROM operation_targets t
			JOIN operations o ON o.id = t.operation_id WHERE %s LIMIT ?`,
		update: `UPDATE operation_targets SET output = ? WHERE operation_id = ? AND host_id = ? AND output = ?`,
		count:  `SELECT COUNT(*) FROM operation_targets t WHERE %s`,
	},
	{
		name: columnLive,
		query: `SELECT o.workspace_id, t.operation_id, t.host_id, t.live FROM operation_targets t
			JOIN operations o ON o.id = t.operation_id WHERE %s LIMIT ?`,
		update: `UPDATE operation_targets SET live = ? WHERE operation_id = ? AND host_id = ? AND live = ?`,
		count:  `SELECT COUNT(*) FROM operation_targets t WHERE %s`,
	},
}

// sealedValueColumns names each column as its queries refer to it.
var sealedValueColumns = map[string]string{columnSpec: "spec_encrypted", columnRequest: "request_sealed",
	columnSchedule: "definition_sealed", columnWorkflow: "definition_sealed",
	columnRunTemplate: "definition_sealed", core.ColumnImport: "content_sealed", core.ColumnConfiguration: "document_sealed", core.ColumnCatalog: "envelope_sealed", core.ColumnAgentInput: "input", columnOutput: "t.output", columnLive: "t.live",
	columnSecondFactor: "key_sealed", columnSecondFactorSetup: "key_sealed"}

// likeEscape quotes a literal for LIKE ... ESCAPE '!'.
var likeEscape = strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`)

// CountUnsealedOperationData counts the stored values that are refused with
// ErrUnsealedData.
func (s *Store) CountUnsealedOperationData(ctx context.Context) (int64, error) {
	var total int64
	for _, col := range sealedColumns {
		column := sealedValueColumns[col.name]
		where := column + ` <> '' AND ` + column + ` NOT LIKE ? ESCAPE '!'`
		var n int64
		if err := s.db.QueryRowContext(ctx, s.bind(fmt.Sprintf(col.count, where)), likeEscape.Replace(sealedPrefix)+"%").Scan(&n); err != nil {
			return 0, fmt.Errorf("count unsealed Operation %s: %w", col.name, err)
		}
		total += n
	}
	return total, nil
}

// rewrapPredicate selects values to move off oldKeyID: those sealed under it
// (any spelling) and every unsealed value, so that a rotation does not report
// itself done while one is left.
func rewrapPredicate(column, oldKeyID string) (string, []any, error) {
	clauses := []string{column + ` NOT LIKE ? ESCAPE '!'`}
	args := []any{likeEscape.Replace(sealedPrefix) + "%"}
	prefixes, err := keyPrefixes(oldKeyID)
	if err != nil {
		return "", nil, err
	}
	for _, prefix := range prefixes {
		clauses = append(clauses, column+` LIKE ? ESCAPE '!'`)
		args = append(args, likeEscape.Replace(prefix)+"%")
	}
	return column + ` <> '' AND (` + strings.Join(clauses, " OR ") + `)`, args, nil
}

// RewrapOperationData moves up to batchSize values per column off oldKeyID
// to the current key. It fails with ErrUnsealedData on an unsealed value. Values are
// replaced only if unchanged since they were read, so a concurrent update
// wins. Repeat until Remaining is 0, then the old key can be dropped.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) RewrapOperationData(ctx context.Context, oldKeyID string, batchSize int) (rewrapped int, remaining int64, err error) {
	var result struct {
		Rewrapped int
		Remaining int64
	}
	defer func() { rewrapped, remaining = result.Rewrapped, result.Remaining }()
	if strings.TrimSpace(oldKeyID) == "" || batchSize < 1 || batchSize > 256 {
		return 0, 0, fmt.Errorf("rewrap Operation data: a key ID and a batch size of 1..256 are required")
	}
	for _, col := range sealedColumns {
		valueColumn := sealedValueColumns[col.name]
		where, args, err := rewrapPredicate(valueColumn, oldKeyID)
		if err != nil {
			return 0, 0, err
		}
		rows, err := s.db.QueryContext(ctx, s.bind(fmt.Sprintf(col.query, where)), append(args, batchSize)...) //nolint:sqlclosecheck // closed early: the next statement needs the connection
		if err != nil {
			return 0, 0, fmt.Errorf("list Operation %s to rewrap: %w", col.name, err)
		}
		type candidate struct {
			workspaceID              domain.WorkspaceID
			operationID, hostID, old string
		}
		var candidates []candidate
		for rows.Next() {
			var c candidate
			if err := rows.Scan(&c.workspaceID, &c.operationID, &c.hostID, &c.old); err != nil {
				sqldialect.CloseRows(rows, s.logger, "rewrap Operation data")
				return 0, 0, fmt.Errorf("scan Operation %s to rewrap: %w", col.name, err)
			}
			candidates = append(candidates, c)
		}
		sqldialect.CloseRows(rows, s.logger, "rewrap Operation data")
		if err := rows.Err(); err != nil {
			return 0, 0, err
		}
		for _, c := range candidates {
			next, changed, err := s.cipher.Rewrap(ctx, c.old, dataAAD(col.name, c.workspaceID, c.operationID, c.hostID))
			if err != nil {
				return 0, 0, fmt.Errorf("rewrap Operation %s of %s: %w", col.name, c.operationID, err)
			}
			if !changed {
				continue
			}
			args := []any{next}
			switch col.name {
			case columnSpec, columnRequest, columnSchedule:
				args = append(args, c.workspaceID, c.operationID, c.old)
			case core.ColumnConfiguration, core.ColumnImport:
				args = append(args, c.workspaceID, c.operationID, c.hostID, c.old)
			default:
				args = append(args, c.operationID, c.hostID, c.old)
			}
			updated, err := s.db.ExecContext(ctx, s.bind(col.update), args...)
			if err != nil {
				return 0, 0, fmt.Errorf("store rewrapped Operation %s: %w", col.name, err)
			}
			n, err := updated.RowsAffected()
			if err != nil {
				return 0, 0, fmt.Errorf("store rewrapped Operation %s: %w", col.name, err)
			}
			if n == 1 { // 0: changed meanwhile; picked up by the next batch
				result.Rewrapped++
			}
		}
	}
	for _, col := range sealedColumns {
		valueColumn := sealedValueColumns[col.name]
		where, args, err := rewrapPredicate(valueColumn, oldKeyID)
		if err != nil {
			return 0, 0, err
		}
		var n int64
		if err := s.db.QueryRowContext(ctx, s.bind(fmt.Sprintf(col.count, where)), args...).Scan(&n); err != nil {
			return 0, 0, fmt.Errorf("count Operation %s to rewrap: %w", col.name, err)
		}
		result.Remaining += n
	}
	return 0, 0, nil
}
