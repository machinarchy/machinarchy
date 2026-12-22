package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// resultStore records what a result writes. Any other store call panics, so a
// refused result cannot store anything unnoticed.
type resultStore struct {
	resource.DispatchStore
	command    resource.AgentCommand
	commandErr error
	runs       []resource.ConfigLocalRun
	catalogs   []bool
	storeErr   error
}

func (s *resultStore) GetAgentRequest(context.Context, string) (resource.AgentCommand, error) {
	return s.command, s.commandErr
}

func (s *resultStore) RecordConfigLocalRun(_ context.Context, run *resource.ConfigLocalRun) (bool, error) {
	if s.storeErr != nil {
		return false, s.storeErr
	}
	s.runs = append(s.runs, *run)
	return true, nil
}

func (s *resultStore) RecordConfigCatalogResult(_ context.Context, _, _ string, succeeded bool, _ string) (bool, error) {
	if s.storeErr != nil {
		return false, s.storeErr
	}
	s.catalogs = append(s.catalogs, succeeded)
	return true, nil
}

func resultAdapter(t *testing.T, store *resultStore) *Adapter {
	t.Helper()
	a, err := New(Dependencies{Sink: &core.Sink{Operations: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestResultFromAnotherAgentIsRefused(t *testing.T) {
	a := resultAdapter(t, &resultStore{command: resource.AgentCommand{AgentID: "agent-1"}})
	err := a.HandleResult(context.Background(), agentv1.Result{AgentID: "agent-2", OperationID: "op", Status: agentv1.StatusSucceeded})
	if err == nil {
		t.Fatal("accepted a result for a command sent to another agent")
	}
}

// The Host is not trusted: only the ID, status and error class of its items are
// kept, and its clock cannot date a run in the future.
func TestLocalRunKeepsOnlyWhatIsTrusted(t *testing.T) {
	store := &resultStore{commandErr: resource.ErrAgentCommandNotFound}
	future := time.Now().Add(24 * time.Hour)
	result := agentv1.Result{AgentID: "agent-1", OperationID: "run-1", CatalogID: "catalog-1", Status: agentv1.StatusSucceeded,
		CompletedAt: &future, Output: []byte(`{"items":[` +
			`{"id":"motd","status":"failed","error":{"class":"io_error","message":"private detail"}},` +
			`{"id":"not an id","status":"failed"}]}`)}
	if err := resultAdapter(t, store).HandleResult(context.Background(), result); err != nil {
		t.Fatal(err)
	}
	if len(store.runs) != 1 {
		t.Fatalf("runs = %d", len(store.runs))
	}
	run := store.runs[0]
	want := resource.ConfigLocalItem{ID: "motd", Status: "failed", ErrorClass: "io_error"}
	if len(run.Items) != 1 || run.Items[0] != want || run.CompletedAt.After(run.ReceivedAt) {
		t.Fatalf("run = %+v", run)
	}
}

// An error means no acknowledgement, so the agent sends the result again.
func TestResultIsNotAcknowledgedWhenItCannotBeStored(t *testing.T) {
	down := errors.New("store is down")
	for name, tc := range map[string]struct {
		store  resultStore
		result agentv1.Result
	}{
		"command lookup": {store: resultStore{commandErr: down}},
		"local run": {store: resultStore{commandErr: resource.ErrAgentCommandNotFound, storeErr: down},
			result: agentv1.Result{CatalogID: "catalog-1", Status: agentv1.StatusSucceeded}},
		"catalog answer": {store: resultStore{commandErr: resource.ErrAgentCommandNotFound, storeErr: down},
			result: agentv1.Result{Capability: agentv1.CapabilityCatalogInstall, Status: agentv1.StatusSucceeded}},
	} {
		if err := resultAdapter(t, &tc.store).HandleResult(context.Background(), tc.result); !errors.Is(err, down) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestCatalogAnswerIsRecorded(t *testing.T) {
	store := &resultStore{commandErr: resource.ErrAgentCommandNotFound}
	a := resultAdapter(t, store)
	for _, status := range []agentv1.OperationStatus{agentv1.StatusSucceeded, agentv1.StatusRejected} {
		if err := a.HandleResult(context.Background(), agentv1.Result{Capability: agentv1.CapabilityCatalogRemove, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	if len(store.catalogs) != 2 || !store.catalogs[0] || store.catalogs[1] {
		t.Fatalf("catalog results = %v", store.catalogs)
	}
}

func TestLocalItemsAreBounded(t *testing.T) {
	var items []string
	for i := range maxLocalItems + 5 {
		items = append(items, fmt.Sprintf(`{"id":"item-%d","status":"changed"}`, i))
	}
	if got := localItems([]byte(`{"items":[` + strings.Join(items, ",") + `]}`)); len(got) != maxLocalItems {
		t.Fatalf("kept %d items", len(got))
	}
	if localItems([]byte("not json")) != nil {
		t.Fatal("kept items of unreadable output")
	}
}

// operationStore serves one Operation and counts how often it is read.
type operationStore struct {
	resultStore
	op    *resource.Operation
	reads int
}

func (s *operationStore) GetOperation(context.Context, domain.WorkspaceID, resource.ID) (*resource.Operation, error) {
	s.reads++
	return s.op, nil
}

func (s *operationStore) StoreAgentResult(context.Context, resource.StoreAgentResultCommand) (bool, error) {
	return false, nil
}

// One result reads (and so decrypts) its Operation once, not once for each
// thing a result can carry.
func TestResultReadsItsOperationOnce(t *testing.T) {
	for _, capability := range []string{agentv1.CapabilitySystemFacts, agentv1.CapabilitySystemPackages, agentv1.TaskConfigApply} {
		t.Run(capability, func(t *testing.T) {
			store := &operationStore{
				resultStore: resultStore{command: resource.AgentCommand{AgentID: "agent-1", OperationID: "op-1"}},
				op:          &resource.Operation{Spec: resource.OperationSpec{Task: resource.TaskSpec{Name: capability}}},
			}
			a, err := New(Dependencies{Sink: &core.Sink{Operations: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}})
			if err != nil {
				t.Fatal(err)
			}
			result := agentv1.Result{AgentID: "agent-1", OperationID: "op-1", Capability: capability, Status: agentv1.StatusSucceeded, Output: []byte(`{}`)}
			if err := a.HandleResult(context.Background(), result); err != nil {
				t.Fatal(err)
			}
			if store.reads != 1 {
				t.Fatalf("the Operation was read %d times, want 1", store.reads)
			}
		})
	}
}
