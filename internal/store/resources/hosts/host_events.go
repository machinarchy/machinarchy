package hosts

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// labelConditions renders label constraints as SQL over managed_host_labels
// (AUDIT A-12). Positive conditions select host IDs through the lookup index;
// negative ones exclude hosts that have a matching row.
func labelConditions(workspaceID domain.WorkspaceID, constraints []domain.LabelConstraint) (string, []any) {
	var sql strings.Builder
	var args []any
	for _, c := range constraints {
		sub := `SELECT host_id FROM managed_host_labels WHERE workspace_id = ? AND label_key = ?`
		subArgs := []any{workspaceID, c.Key}
		if c.Op == domain.LabelIn || c.Op == domain.LabelNotIn {
			sub += ` AND label_value IN (` + placeholders(len(c.Values)) + `)`
			for _, value := range c.Values {
				subArgs = append(subArgs, value)
			}
		}
		switch c.Op {
		case domain.LabelExists, domain.LabelIn:
			sql.WriteString(` AND id IN (` + sub + `)`)
		case domain.LabelNotExists, domain.LabelNotIn:
			sql.WriteString(` AND id NOT IN (` + sub + `)`)
		default:
			continue
		}
		args = append(args, subArgs...)
	}
	return sql.String(), args
}

// writeHostLabels mirrors a Host's labels into managed_host_labels in the
// transaction that writes the Host.
func (s *Store) writeHostLabels(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id resource.ID, labels map[string]string) error {
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM managed_host_labels WHERE host_id = ?`), string(id)); err != nil {
		return fmt.Errorf("clear Host labels: %w", err)
	}
	if len(labels) == 0 {
		return nil
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	values := make([]string, 0, len(keys))
	args := make([]any, 0, 4*len(keys))
	for _, key := range keys {
		values = append(values, "(?, ?, ?, ?)")
		args = append(args, string(id), workspaceID, key, labels[key])
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO managed_host_labels (host_id, workspace_id, label_key, label_value) VALUES `+
		strings.Join(values, ", ")), args...); err != nil {
		return fmt.Errorf("index Host labels: %w", err)
	}
	return nil
}
