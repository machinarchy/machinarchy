// Package eventing defines versioned event and command contracts for the
// control plane. It contains no transport or persistence implementation.
package eventing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const (
	ConsumerControlManager = "control-manager"
	MaxEventPayloadBytes   = 64 << 10
	AccessProfileChanged   = "machinarchy.access-profile.changed"
	OperationCreated       = "machinarchy.operation.created"
	// OperationFinished is published once, with the transition of an
	// Operation to a final state.
	OperationFinished = "machinarchy.operation.finished"
	// ScheduleChanged is published when a schedule is created, changed,
	// enabled or disabled.
	ScheduleChanged = "machinarchy.schedule.changed"
)

type Subject struct {
	Kind       string      `json:"kind"`
	ID         resource.ID `json:"id"`
	Generation uint64      `json:"generation"`
	Revision   uint64      `json:"revision"`
}

type Actor struct {
	UserID     int `json:"userId,omitempty"`
	APITokenID int `json:"apiTokenId,omitempty"`
}

// Envelope is an immutable integration fact. Data contains a typed payload for
// Type and SchemaVersion; resource notifications must not embed snapshots.
type Envelope struct {
	ID            resource.ID        `json:"id"`
	Type          string             `json:"type"`
	SchemaVersion uint16             `json:"schemaVersion"`
	OccurredAt    time.Time          `json:"occurredAt"`
	Producer      string             `json:"producer"`
	WorkspaceID   domain.WorkspaceID `json:"workspaceId"`
	Subject       Subject            `json:"subject"`
	CorrelationID string             `json:"correlationId"`
	CausationID   string             `json:"causationId"`
	Actor         *Actor             `json:"actor,omitempty"`
	Data          json.RawMessage    `json:"data"`
}

type HostChange struct {
	Change string `json:"change"`
}
type AccessProfileChange struct {
	Revision uint64 `json:"revision"`
}
type OperationChange struct {
	Revision uint64 `json:"revision"`
}

// OperationFinish is the payload of OperationFinished. OwnerKind and OwnerID
// are both empty for an Operation nothing owns.
type OperationFinish struct {
	Revision  uint64 `json:"revision"`
	State     string `json:"state"`
	OwnerKind string `json:"ownerKind,omitempty"`
	OwnerID   string `json:"ownerId,omitempty"`
}

const (
	HostCreated           = "machinarchy.host.created"
	HostSpecChanged       = "machinarchy.host.spec-changed"
	HostDeletionRequested = "machinarchy.host.deletion-requested"
	HostDeleted           = "machinarchy.host.deleted"
	ConfigurationChanged  = "machinarchy.runtime-config.changed"
)

type RuntimeConfigChange struct {
	Revision uint64 `json:"revision"`
}

func NewHostEvent(eventType string, workspaceID domain.WorkspaceID, subject Subject, change string, now time.Time, correlationID, causationID string, actor *Actor) (Envelope, error) {
	id, err := resource.NewResourceID()
	if err != nil {
		return Envelope{}, err
	}
	data, err := json.Marshal(HostChange{Change: change})
	if err != nil {
		return Envelope{}, err
	}
	event := Envelope{ID: id, Type: eventType, SchemaVersion: 1, OccurredAt: now.UTC(), Producer: "machinarchy.persistence",
		WorkspaceID: workspaceID, Subject: subject, CorrelationID: correlationID, CausationID: causationID, Actor: actor, Data: data}
	if err := event.Validate(); err != nil {
		return Envelope{}, err
	}
	return event, nil
}

// NewScheduleEvent builds a ScheduleChanged event.
func NewScheduleEvent(workspaceID domain.WorkspaceID, scheduleID resource.ID, revision uint64, now time.Time) (Envelope, error) {
	id, err := resource.NewResourceID()
	if err != nil {
		return Envelope{}, err
	}
	data, err := json.Marshal(struct {
		Revision uint64 `json:"revision"`
	}{revision})
	if err != nil {
		return Envelope{}, err
	}
	event := Envelope{ID: id, Type: ScheduleChanged, SchemaVersion: 1, OccurredAt: now.UTC(), Producer: "machinarchy.persistence",
		WorkspaceID: workspaceID, Subject: Subject{Kind: "schedule", ID: scheduleID, Generation: revision, Revision: revision}, Data: data}
	return event, event.Validate()
}

func (e Envelope) Validate() error {
	if e.ID.Validate() != nil || e.WorkspaceID <= 0 || e.Subject.ID.Validate() != nil ||
		e.Subject.Generation == 0 || e.Subject.Revision == 0 || e.SchemaVersion == 0 || e.OccurredAt.IsZero() ||
		strings.TrimSpace(e.Producer) == "" || strings.TrimSpace(e.Type) == "" || len(e.Type) > 128 || len(e.Data) == 0 || len(e.Data) > MaxEventPayloadBytes {
		return errors.New("event envelope is missing required fields or exceeds bounds")
	}
	switch e.Type {
	case HostCreated, HostSpecChanged, HostDeletionRequested, HostDeleted:
		if e.Subject.Kind != "host" {
			return errors.New("host event subject kind is invalid")
		}
		var payload HostChange
		if err := json.Unmarshal(e.Data, &payload); err != nil || payload.Change == "" || len(payload.Change) > 64 {
			return errors.New("event payload is invalid")
		}
	case ConfigurationChanged:
		if err := validateRevisionPayload(e, "runtime-config", "runtime configuration"); err != nil {
			return err
		}
	case AccessProfileChanged:
		if err := validateRevisionPayload(e, "access-profile", "access profile"); err != nil {
			return err
		}
	case OperationCreated:
		if err := validateRevisionPayload(e, "operation", "operation"); err != nil {
			return err
		}
	case ScheduleChanged:
		if err := validateRevisionPayload(e, "schedule", "schedule"); err != nil {
			return err
		}
	case OperationFinished:
		if err := validateRevisionPayload(e, "operation", "operation"); err != nil {
			return err
		}
		var payload OperationFinish
		if err := json.Unmarshal(e.Data, &payload); err != nil || payload.State == "" || (payload.OwnerKind == "") != (payload.OwnerID == "") ||
			len(payload.State) > 64 || len(payload.OwnerKind) > 64 || len(payload.OwnerID) > 64 {
			return errors.New("finished Operation event payload is invalid")
		}
	default:
		return fmt.Errorf("unsupported Host event type %q", e.Type)
	}
	if e.SchemaVersion != 1 {
		return fmt.Errorf("unsupported schema version %d for %s", e.SchemaVersion, e.Type)
	}
	if len(e.CorrelationID) > 128 || len(e.CausationID) > 128 {
		return errors.New("event correlation identifiers exceed bounds")
	}
	return nil
}

// OutboxStore is the small durable-delivery port used by local dispatchers.
// Claim is at-least-once: expired claims may be returned again after a crash.
type OutboxStore interface {
	Claim(context.Context, string, string, time.Time, time.Duration, int) ([]ClaimedEvent, error)
	Acknowledge(context.Context, string, string, resource.ID, time.Time) error
	Retry(context.Context, string, string, resource.ID, time.Time, string) error
	Quarantine(context.Context, string, string, resource.ID, time.Time, string) error
	// Prune deletes at most limit events whose deliveries all ended long ago
	// and returns how many. Fewer than limit means none is left.
	Prune(ctx context.Context, now time.Time, limit int) (int64, error)
}

type ClaimedEvent struct {
	Envelope Envelope
	Attempt  int
}

// validateRevisionPayload checks the subject kind and that the payload names
// the subject's revision; the three revisioned payloads share that rule
// (AUDIT X-10).
func validateRevisionPayload(e Envelope, kind, label string) error {
	if e.Subject.Kind != kind {
		return fmt.Errorf("%s event subject kind is invalid", label)
	}
	var payload struct {
		Revision uint64 `json:"revision"`
	}
	if err := json.Unmarshal(e.Data, &payload); err != nil || payload.Revision == 0 || payload.Revision != e.Subject.Revision {
		return fmt.Errorf("%s event payload is invalid", label)
	}
	return nil
}
