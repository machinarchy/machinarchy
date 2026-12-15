package core

import (
	"context"
	"database/sql"
	"fmt"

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
