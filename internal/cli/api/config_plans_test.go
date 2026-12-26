package api_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// The CLI declares its own plan types; every field the server sends must have
// a place in them, with the same name and type.
func TestConfigPlanMatchesTheServer(t *testing.T) {
	served := service.ConfigPlanView{ID: "p", AssignmentID: "a", AssignmentVersion: 1, ConfigurationID: "c", Revision: 2,
		DocumentSHA256: "d", CreatedBy: resource.ActorRef{UserID: 1, APITokenID: 2}, State: "complete", Hash: "h",
		Hosts: []service.ConfigPlanHostView{{HostID: "h", Name: "web", OperationID: "o", State: "observed", ErrorClass: "e",
			Explanation: &resource.Explanation{Summary: "s", Ran: resource.RanNo, Why: "w", Next: "n", Command: "c"},
			Items: []service.ConfigPlanItemView{{ID: "i", Type: "file", Status: configv1.StatusDrifted, Requires: []string{"j"},
				Error:   &configv1.ItemError{Class: configv1.ClassConflict, Message: "m"},
				Changes: []configv1.Change{{Property: "mode", From: "a", To: "b"}}, Truncated: true, Fingerprint: "f",
				Conflicts: []resource.ConfigPlanConflict{{ItemID: "i", AssignmentID: "a2", AssignmentName: "n", OtherItemID: "j"}}}}}}}
	sent, err := json.Marshal(served)
	if err != nil {
		t.Fatal(err)
	}
	var received api.ConfigPlan
	decoder := json.NewDecoder(bytes.NewReader(sent))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&received); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(received)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent, again) {
		t.Errorf("the CLI lost or changed fields:\n server %s\n CLI    %s", sent, again)
	}
}

// The CLI reads every field of an apply the server sends.
func TestConfigApplyMatchesTheServer(t *testing.T) {
	served := service.ConfigApplyView{PlanID: "p", RolloutID: "r", AssignmentID: "a", Revision: 2, CreatedBy: resource.ActorRef{UserID: 1, APITokenID: 2}, State: "complete",
		Hosts: []service.ConfigApplyHostView{{HostID: "h", Name: "web", OperationID: "o", State: "failed", ErrorClass: "e",
			Items: []service.ConfigApplyItemView{{ID: "i", Type: "file", Status: configv1.StatusFailed,
				Error: &configv1.ItemError{Class: configv1.ClassIOError, Message: "m"}, HostMayHaveChanged: true, Truncated: true, BlockedBy: []string{"j"},
				Changes: []configv1.Change{{Property: "mode", From: "0600", To: "0644"}}}}}}}
	sent, err := json.Marshal(served)
	if err != nil {
		t.Fatal(err)
	}
	var received api.ConfigApply
	decoder := json.NewDecoder(bytes.NewReader(sent))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&received); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(received)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent, again) {
		t.Errorf("the CLI lost or changed fields:\n server %s\n CLI    %s", sent, again)
	}
}

// The CLI reads every field of a rollout the server sends.
func TestConfigRolloutMatchesTheServer(t *testing.T) {
	at := time.Date(2026, 12, 10, 1, 2, 3, 0, time.UTC)
	served := service.ConfigRolloutView{ID: "r", AssignmentID: "a", PlanID: "p", State: resource.RolloutPaused, Reason: "why",
		BatchSize: 2, FailureThreshold: 1, CanarySize: 1, ReleasedBatch: 1, Failures: 1, TotalFailures: 2, Actor: resource.ActorRef{UserID: 1, APITokenID: 2},
		Approval:  &resource.OperationApproval{ExpiresAt: at, Decision: resource.ApprovalApproved, DecidedByUserID: 3, DecidedAt: &at},
		CreatedAt: at, UpdatedAt: at, ExpiresAt: at,
		Batches: []resource.ConfigRolloutBatch{{Number: 1, State: resource.RolloutBatchFinished, Hosts: 2, Succeeded: 1, Failed: 1}},
		Hosts:   []service.ConfigRolloutHostView{{HostID: "h", Name: "web", Batch: 1, State: resource.RolloutHostFailed, ErrorClass: "e", OperationID: "o"}}}
	sent, err := json.Marshal(served)
	if err != nil {
		t.Fatal(err)
	}
	var received api.ConfigRollout
	decoder := json.NewDecoder(bytes.NewReader(sent))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&received); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(received)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent, again) {
		t.Errorf("the CLI lost or changed fields:\n server %s\n CLI    %s", sent, again)
	}
}

// The CLI reads every field of a rollout summary the server sends.
func TestConfigRolloutSummaryMatchesTheServer(t *testing.T) {
	at := time.Date(2026, 12, 10, 1, 2, 3, 0, time.UTC)
	approval := &resource.OperationApproval{ExpiresAt: at, Decision: resource.ApprovalApproved, DecidedByUserID: 3, DecidedAt: &at}
	served := resource.ConfigRolloutSummary{ID: "r", AssignmentID: "a", PlanID: "p", State: resource.RolloutPaused, Reason: "why",
		Hosts: 2, ReleasedBatch: 1, TotalFailures: 2, CanarySize: 1, Actor: resource.ActorRef{UserID: 1, APITokenID: 2},
		Approval: approval, TwoStages: true, SecondApproval: approval, CreatedAt: at, UpdatedAt: at, ExpiresAt: at}
	sent, err := json.Marshal(served)
	if err != nil {
		t.Fatal(err)
	}
	var received api.ConfigRolloutSummary
	decoder := json.NewDecoder(bytes.NewReader(sent))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&received); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(received)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent, again) {
		t.Errorf("the CLI lost or changed fields:\n server %s\n CLI    %s", sent, again)
	}
}

// The CLI reads every field of a plan summary the server sends.
func TestConfigPlanSummaryMatchesTheServer(t *testing.T) {
	at := time.Date(2026, 12, 10, 1, 2, 3, 0, time.UTC)
	served := resource.ConfigPlanSummary{ID: "p", AssignmentID: "a", AssignmentVersion: 3, ConfigurationID: "c", Revision: 2,
		DocumentSHA256: "bb", CreatedAt: at, CreatedBy: resource.ActorRef{UserID: 1, APITokenID: 2}, Items: 2, Hosts: 3, Applied: true}
	sent, err := json.Marshal(served)
	if err != nil {
		t.Fatal(err)
	}
	var received api.ConfigPlanSummary
	decoder := json.NewDecoder(bytes.NewReader(sent))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&received); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(received)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent, again) {
		t.Errorf("the CLI lost or changed fields:\n server %s\n CLI    %s", sent, again)
	}
}
