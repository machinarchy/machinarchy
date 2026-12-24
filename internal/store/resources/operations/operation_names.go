package operations

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// nameSummaries names each run from its sealed spec. A run whose spec cannot be
// read stays listed, without its title.
func (s *Store) nameSummaries(ctx context.Context, workspaceID domain.WorkspaceID, summaries []resource.OperationSummary, specs []string) {
	unreadable := 0
	for i := range summaries {
		if err := s.nameSummary(ctx, workspaceID, specs[i], &summaries[i]); err != nil {
			unreadable++
		}
	}
	if unreadable > 0 {
		s.logger.WarnContext(ctx, "list Operations: some specs could not be read, so their titles are missing",
			"workspace_id", workspaceID, "count", unreadable)
	}
}

// nameSummary reads what a command's run is called from its sealed spec.
func (s *Store) nameSummary(ctx context.Context, workspaceID domain.WorkspaceID, sealed string, summary *resource.OperationSummary) error {
	if sealed == "" {
		return nil
	}
	plain, err := s.cipher.Open(ctx, sealed, dataAAD(columnSpec, workspaceID, string(summary.ID), ""))
	if err != nil {
		return err
	}
	var spec struct {
		Task     resource.TaskSpec        `json:"task"`
		Template *resource.RunTemplateRef `json:"template"`
	}
	if err := json.Unmarshal(plain, &spec); err != nil {
		return err
	}
	summary.Command, summary.Template = resource.CommandTitle(spec.Task.Argv()), spec.Template
	return nil
}

// placeTargets fills the environments the Hosts of the listed runs are in now,
// in one query. A deleted Host and one in no environment both read as 0.
func (s *Store) placeTargets(ctx context.Context, workspaceID domain.WorkspaceID, summaries []resource.OperationSummary, index map[resource.ID]int) error {
	args := make([]any, 0, len(summaries)+1)
	args = append(args, workspaceID)
	for _, summary := range summaries {
		args = append(args, string(summary.ID))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT t.operation_id, COALESCE(h.environment_id, 0)
		FROM operation_targets t LEFT JOIN managed_hosts h ON h.id = t.host_id AND h.workspace_id = ?
		WHERE t.operation_id IN (?`+strings.Repeat(",?", len(summaries)-1)+`)`), args...)
	if err != nil {
		return fmt.Errorf("place Operation targets: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query place operation targets") }()
	for rows.Next() {
		var id string
		var environmentID int
		if err := rows.Scan(&id, &environmentID); err != nil {
			return fmt.Errorf("read the environment of an Operation target: %w", err)
		}
		summary := &summaries[index[resource.ID(id)]]
		summary.HostEnvironments = append(summary.HostEnvironments, environmentID)
	}
	return rows.Err()
}
