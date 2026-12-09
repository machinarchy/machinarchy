package service

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/agent"
	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// queued returns the agent commands due at now and acknowledges them, as an
// agent that received them would.
func queued(t *testing.T, f *managedFixture, now time.Time) []resource.AgentCommand {
	t.Helper()
	rows := f.stores.Operations.(resource.AgentDeliveryRepository)
	due, err := rows.ListDueAgentCommands(context.Background(), now, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []resource.AgentCommand
	for _, c := range due {
		if c.Type != resource.AgentCommandCatalogInstall && c.Type != resource.AgentCommandCatalogRemove {
			continue
		}
		if err := rows.MarkAgentCommandDelivered(context.Background(), c, now); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// answer sends the agent's result of a catalog command through the dispatcher.
func answer(t *testing.T, f *managedFixture, c resource.AgentCommand, status agentv1.OperationStatus, code string) {
	t.Helper()
	adapter, err := agent.New(agent.Dependencies{Sink: &core.Sink{Operations: f.stores.Operations, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := adapter.HandleResult(context.Background(), agentv1.Result{ProtocolVersion: agentv1.ProtocolVersion, AgentID: c.AgentID,
		OperationID: c.AgentOperationID, Capability: string(c.Type), Status: status, Code: code, AcceptedAt: now, CompletedAt: &now}); err != nil {
		t.Fatal(err)
	}
}

func catalogsOf(t *testing.T, f *managedFixture, assignment *resource.ConfigAssignment) []resource.ConfigCatalog {
	t.Helper()
	list, err := f.service.catalogs.ListConfigCatalogs(context.Background(), assignment.WorkspaceID, assignment.ID)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func syncAt(t *testing.T, f *managedFixture, assignment *resource.ConfigAssignment, now time.Time) {
	t.Helper()
	if err := f.service.SyncConfigCatalogs(context.Background(), assignment.WorkspaceID, now); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogIsInstalledAndRemovedOnPause(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		key := catalogFixture(t, f, 1)
		assignment := localAssignment(t, f, nil)
		now := time.Now().UTC().Truncate(time.Second)

		syncAt(t, f, assignment, now)
		commands := queued(t, f, now)
		if len(commands) != 1 || commands[0].Type != resource.AgentCommandCatalogInstall || commands[0].AgentID != "agent-1" {
			t.Fatalf("commands = %+v", commands)
		}
		stored := catalogsOf(t, f, assignment)[0]
		if sent := openCatalog(t, key, &resource.ConfigCatalog{Envelope: commands[0].Input}); sent.Revision != 1 || sent.CatalogID != stored.CatalogID {
			t.Fatalf("sent catalog = %+v", sent)
		}
		if stored.Delivery != resource.CatalogInstalling || stored.OperationID != commands[0].AgentOperationID {
			t.Fatalf("stored = %+v", stored)
		}
		// A result from another agent changes nothing.
		forged := commands[0]
		forged.AgentID = "agent-2"
		answer(t, f, forged, agentv1.StatusSucceeded, "")
		if got := catalogsOf(t, f, assignment)[0]; got.Delivery != resource.CatalogInstalling {
			t.Fatalf("after another agent's result = %s", got.Delivery)
		}
		answer(t, f, commands[0], agentv1.StatusSucceeded, "")
		if got := catalogsOf(t, f, assignment)[0]; got.Delivery != resource.CatalogInstalled || got.NotConvergingLocally() {
			t.Fatalf("after the result = %+v", got)
		}
		syncAt(t, f, assignment, now.Add(10*time.Minute))
		if again := queued(t, f, now.Add(10*time.Minute)); len(again) != 0 {
			t.Fatalf("an installed catalog was sent again: %+v", again)
		}

		// A suppression takes the catalog back, once.
		paused := now.Add(11 * time.Minute)
		pause, err := f.service.PauseConfigEnforcement(ctx, f.operator, "local", resource.PauseSuppression, "", paused, paused.Add(time.Hour), "incident")
		if err != nil {
			t.Fatal(err)
		}
		syncAt(t, f, assignment, paused.Add(time.Second))
		removes := queued(t, f, paused.Add(time.Second))
		if len(removes) != 1 || removes[0].Type != resource.AgentCommandCatalogRemove || removes[0].AgentID != "agent-1" {
			t.Fatalf("on suppression = %+v", removes)
		}
		var input agentv1.CatalogRemoveInput
		if err := agentv1.DecodeStrict(removes[0].Input, &input); err != nil || input.CatalogID != stored.CatalogID {
			t.Fatalf("remove input = %+v, %v", input, err)
		}
		syncAt(t, f, assignment, paused.Add(time.Minute))
		if again := queued(t, f, paused.Add(time.Minute)); len(again) != 0 {
			t.Fatalf("removal sent again while awaited: %+v", again)
		}
		// Unanswered, it is sent again until the catalog expires.
		retry := paused.Add(10 * time.Minute)
		syncAt(t, f, assignment, retry)
		removes = queued(t, f, retry)
		if len(removes) != 1 || removes[0].Type != resource.AgentCommandCatalogRemove {
			t.Fatalf("retried removal = %+v", removes)
		}
		answer(t, f, removes[0], agentv1.StatusSucceeded, "")
		if got := catalogsOf(t, f, assignment)[0]; got.Delivery != resource.CatalogRemoved {
			t.Fatalf("after the removal = %s", got.Delivery)
		}
		syncAt(t, f, assignment, retry.Add(10*time.Minute))
		if again := queued(t, f, retry.Add(10*time.Minute)); len(again) != 0 {
			t.Fatalf("a removed catalog was removed again: %+v", again)
		}

		// When the pause ends a new revision is installed.
		if err := f.service.ResumeConfigEnforcement(ctx, f.operator, "local", string(pause.ID)); err != nil {
			t.Fatal(err)
		}
		resumed := retry.Add(11 * time.Minute)
		syncAt(t, f, assignment, resumed)
		commands = queued(t, f, resumed)
		if len(commands) != 1 || commands[0].Type != resource.AgentCommandCatalogInstall || catalogsOf(t, f, assignment)[0].Revision != 2 {
			t.Fatalf("after resuming = %+v", commands)
		}
	})
}

func TestCatalogIsRemovedFromASuspendedHost(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		catalogFixture(t, f, 2)
		assignment := localAssignment(t, f, nil)
		now := time.Now().UTC().Truncate(time.Second)
		syncAt(t, f, assignment, now)
		if got := queued(t, f, now); len(got) != 2 {
			t.Fatalf("installs = %d", len(got))
		}
		suspended := catalogsOf(t, f, assignment)[0].HostID
		entry, err := f.service.CheckConfigAssignment(context.Background(), assignment, now)
		if err != nil || entry == nil {
			t.Fatalf("check = %+v, %v", entry, err)
		}
		err = f.stores.ResourceHosts.(resource.ConfigEnforcementRepository).RecordConfigEnforcement(context.Background(),
			&resource.ConfigEnforcement{ReconciliationID: entry.ID, WorkspaceID: assignment.WorkspaceID, AssignmentID: assignment.ID,
				Outcome: resource.EnforceClean, HandledAt: now},
			[]resource.ConfigEnforcementAttempt{{AssignmentID: assignment.ID, AssignmentVersion: assignment.ResourceVersion, HostID: suspended,
				ItemID: "motd", Attempts: resource.MaxEnforceAttempts, LastAttemptAt: now, SuspendedAt: now, SuspendedReason: "kept drifting"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		syncAt(t, f, assignment, now.Add(time.Minute))
		got := queued(t, f, now.Add(time.Minute))
		if len(got) != 1 || got[0].Type != resource.AgentCommandCatalogRemove {
			t.Fatalf("on suspension = %+v", got)
		}
		for _, c := range catalogsOf(t, f, assignment) {
			if (c.HostID == suspended) != (c.Delivery == resource.CatalogRemoving) {
				t.Fatalf("catalog of %s is %s", c.HostID, c.Delivery)
			}
		}
	})
}

func TestCatalogIsRemovedWhenLocalConvergenceIsTurnedOff(t *testing.T) {
	f := newManagedFixture(t)
	catalogFixture(t, f, 1)
	assignment := localAssignment(t, f, nil)
	now := time.Now().UTC().Truncate(time.Second)
	syncAt(t, f, assignment, now)
	queued(t, f, now)
	spec := assignment.ConfigAssignmentSpec
	spec.LocalConvergence, spec.LocalIntervalSeconds, spec.LocalWindowSeconds = false, 0, 0
	if _, err := f.service.UpdateConfigAssignment(context.Background(), f.operator, assignment.ID, assignment.ResourceVersion, spec, ""); err != nil {
		t.Fatal(err)
	}
	syncAt(t, f, assignment, now.Add(time.Minute))
	if got := queued(t, f, now.Add(time.Minute)); len(got) != 1 || got[0].Type != resource.AgentCommandCatalogRemove {
		t.Fatalf("commands = %+v", got)
	}
}

func TestCatalogNotConvergingLocally(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		catalogFixture(t, f, 1)
		assignment := localAssignment(t, f, nil)
		now := time.Now().UTC().Truncate(time.Second)
		syncAt(t, f, assignment, now)
		commands := queued(t, f, now)
		answer(t, f, commands[0], agentv1.StatusRejected, agentv1.CodeLocalConvergenceDisabled)
		got := catalogsOf(t, f, assignment)[0]
		if got.Delivery != resource.CatalogRefused || !got.NotConvergingLocally() {
			t.Fatalf("after the refusal = %+v", got)
		}
		// It is tried again with the next signature, and stays marked until answered.
		later := now.Add(31 * time.Minute)
		syncAt(t, f, assignment, later)
		commands = queued(t, f, later)
		if got = catalogsOf(t, f, assignment)[0]; len(commands) != 1 || got.Revision != 2 || !got.NotConvergingLocally() {
			t.Fatalf("tried again = %+v, %+v", commands, got)
		}
		answer(t, f, commands[0], agentv1.StatusSucceeded, "")
		if got = catalogsOf(t, f, assignment)[0]; got.NotConvergingLocally() {
			t.Fatalf("after a success = %+v", got)
		}
	})
}

func TestCatalogInstallUnanswered(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		catalogFixture(t, f, 1)
		assignment := localAssignment(t, f, nil)
		now := time.Now().UTC().Truncate(time.Second)
		syncAt(t, f, assignment, now)

		// A command that never reached the agent is sent again, same revision.
		second := now.Add(6 * time.Minute)
		syncAt(t, f, assignment, second)
		commands := queued(t, f, second)
		if got := catalogsOf(t, f, assignment)[0]; len(commands) != 1 || got.Revision != 1 || got.OperationID != commands[0].AgentOperationID {
			t.Fatalf("sent again = %+v, %+v", commands, got)
		}
		// One the agent took and never answered: it does not know the command.
		third := second.Add(6 * time.Minute)
		syncAt(t, f, assignment, third)
		got := catalogsOf(t, f, assignment)[0]
		if again := queued(t, f, third); len(again) != 0 || got.Delivery != resource.CatalogRefused || got.ResultCode != resource.CatalogUnanswered ||
			!got.NotConvergingLocally() {
			t.Fatalf("unanswered = %+v, %+v", again, got)
		}
	})
}
