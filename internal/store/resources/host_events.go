package resources

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// InsertHostEvent writes a Host event and its Control Manager delivery in
// tx, so the Host is reconciled once tx commits. bind adapts placeholders to
// the dialect. Other stores use it when a change of theirs affects a Host
// (an agent binding, AUDIT F17-04).
func InsertHostEvent(ctx context.Context, tx *sql.Tx, bind func(string) string, event eventing.Envelope) error {
	actor := event.Actor
	payload := string(event.Data)
	var actorUserID, actorTokenID any
	if actor != nil {
		if actor.UserID > 0 {
			actorUserID = actor.UserID
		}
		if actor.APITokenID > 0 {
			actorTokenID = actor.APITokenID
		}
	}
	_, err := tx.ExecContext(ctx, bind(`INSERT INTO outbox_events (
		event_id, event_type, schema_version, occurred_at, producer, workspace_id,
		subject_kind, subject_id, subject_generation, subject_revision, correlation_id,
		causation_id, actor_user_id, actor_token_id, payload, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`), string(event.ID), event.Type, event.SchemaVersion,
		sqldialect.Time(event.OccurredAt), event.Producer, event.WorkspaceID, event.Subject.Kind, string(event.Subject.ID),
		event.Subject.Generation, event.Subject.Revision, event.CorrelationID, event.CausationID,
		actorUserID, actorTokenID, payload, sqldialect.Time(event.OccurredAt))
	if err != nil {
		return fmt.Errorf("insert Host outbox event: %w", err)
	}
	_, err = tx.ExecContext(ctx, bind(`INSERT INTO outbox_deliveries (event_id, consumer_group, available_at_ns)
		VALUES (?, ?, ?)`), string(event.ID), eventing.ConsumerControlManager, event.OccurredAt.UnixNano())
	if err != nil {
		return fmt.Errorf("create Host outbox delivery: %w", err)
	}
	return nil
}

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
