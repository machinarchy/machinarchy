package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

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
		c, err := rows.GetQueuedAgentCommand(context.Background(), c.AgentID, c.CommandID) // with what it carries
		if err != nil {
			t.Fatal(err)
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
	list, err := f.service.ConfigCatalogService.catalogs.ListConfigCatalogs(context.Background(), assignment.WorkspaceID, assignment.ID)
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
	t.Parallel()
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
	t.Parallel()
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

func TestCatalogOfAnAssignmentStoredAboveTheCeiling(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		key := catalogFixture(t, f, 1)
		assignment := localAssignment(t, f, nil)
		// Saved before the ceiling: interval 6h, window 24h.
		if _, err := f.stores.DB.ExecContext(ctx, `UPDATE config_assignments SET local_interval_seconds=21600, local_window_seconds=86400`); err != nil {
			t.Fatal(err)
		}
		stored, err := f.service.GetConfigAssignment(ctx, f.operator, string(assignment.ID))
		if err != nil || stored.LocalWindowSeconds != 86400 {
			t.Fatalf("stored = %+v, %v", stored, err)
		}
		now := time.Now().UTC().Truncate(time.Second)
		syncAt(t, f, assignment, now)
		commands := queued(t, f, now)
		if len(commands) != 1 {
			t.Fatalf("commands = %+v", commands)
		}
		sent := openCatalog(t, key, &resource.ConfigCatalog{Envelope: commands[0].Input})
		if got := sent.ExpiresAt.Sub(sent.IssuedAt); got != resource.MaxLocalWindow {
			t.Fatalf("catalog lasts %s", got)
		}
		// The interval is limited too: a catalog lasts at least two of them.
		if got := sent.Interval(); got != resource.MaxLocalInterval {
			t.Fatalf("catalog interval = %s", got)
		}
		// The next pass keeps that catalog instead of signing it again.
		syncAt(t, f, assignment, now.Add(time.Minute))
		kept, err := f.service.ConfigCatalogService.catalogs.GetConfigCatalog(ctx, assignment.WorkspaceID, assignment.ID, resource.ID(sent.HostID))
		if err != nil || kept.Revision != sent.Revision {
			t.Fatalf("catalog after the next pass = %+v, %v", kept, err)
		}
		if _, err := f.service.UpdateConfigAssignment(ctx, f.operator, stored.ID, stored.ResourceVersion, stored.ConfigAssignmentSpec, ""); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("a change above the ceiling = %v", err)
		}
	})
}

func TestCatalogIsRemovedWhenLocalConvergenceIsTurnedOff(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// localRun delivers the result of a run the agent made on its own, as it does
// on reconnect.
func localRun(t *testing.T, f *managedFixture, catalog resource.ConfigCatalog, operation string, revision int64, at time.Time,
	suspended bool, items ...configv1.ItemResult) {
	t.Helper()
	adapter, err := agent.New(agent.Dependencies{Sink: &core.Sink{Operations: f.stores.Operations, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}})
	if err != nil {
		t.Fatal(err)
	}
	output, err := json.Marshal(configv1.TaskOutput{Items: items})
	if err != nil {
		t.Fatal(err)
	}
	result := agentv1.Result{ProtocolVersion: agentv1.ProtocolVersion, AgentID: catalog.AgentID, OperationID: operation,
		Capability: agentv1.TaskConfigApply, Status: agentv1.StatusSucceeded, Output: output, AcceptedAt: at, CompletedAt: &at,
		CatalogID: catalog.CatalogID, CatalogRevision: revision, CatalogSuspended: suspended}
	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := adapter.HandleResult(context.Background(), result); err != nil {
		t.Fatal(err)
	}
}

// localRuns reads the kept runs of the assignment, newest first.
func localRuns(t *testing.T, f *managedFixture, assignment *resource.ConfigAssignment) []resource.ConfigLocalRun {
	t.Helper()
	// The assignment ID is one the store made, so it needs no binding.
	rows, err := f.stores.DB.QueryContext(context.Background(), `SELECT operation_id,host_id,catalog_suspended,items FROM config_local_runs
		WHERE assignment_id='`+string(assignment.ID)+`' ORDER BY completed_at DESC, operation_id DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var runs []resource.ConfigLocalRun
	for rows.Next() {
		var run resource.ConfigLocalRun
		var suspended int
		var items []byte
		if err := rows.Scan(&run.OperationID, &run.HostID, &suspended, &items); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(items, &run.Items); err != nil {
			t.Fatal(err)
		}
		run.CatalogSuspended = suspended != 0
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return runs
}

// An offline agent keeps running its catalog; on reconnect it reports every
// run, some more than once, and each is stored once.
func TestLocalRunsAreStoredOnceOnReconnect(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		catalogFixture(t, f, 1)
		assignment := localAssignment(t, f, nil)
		now := time.Now().UTC().Truncate(time.Second).Add(-3 * time.Hour)
		syncAt(t, f, assignment, now)
		answer(t, f, queued(t, f, now)[0], agentv1.StatusSucceeded, "")
		held := catalogsOf(t, f, assignment)[0]
		// The controller signs again while the agent is away.
		syncAt(t, f, assignment, now.Add(31*time.Minute))

		changed := configv1.ItemResult{ID: "motd", Type: configv1.TypeFile, Status: configv1.StatusChanged}
		failed := configv1.ItemResult{ID: "motd", Type: configv1.TypeFile, Status: configv1.StatusFailed}
		for range 2 {
			localRun(t, f, held, "local-1", 1, now.Add(15*time.Minute), false, changed)
			localRun(t, f, held, "local-2", 1, now.Add(30*time.Minute), true, failed)
		}
		runs := localRuns(t, f, assignment)
		if len(runs) != 2 || runs[0].OperationID != "local-2" || !runs[0].CatalogSuspended || runs[0].HostID != held.HostID ||
			len(runs[0].Items) != 1 || runs[0].Items[0].Status != string(configv1.StatusFailed) {
			t.Fatalf("runs = %+v", runs)
		}
		// An older run that arrives late does not replace the newest.
		localRun(t, f, held, "local-0", 1, now.Add(time.Minute), false, changed)

		// Nothing is kept of a run of a catalog the agent does not hold: another
		// agent's, or a revision never signed.
		stranger := held
		stranger.AgentID = "agent-2"
		localRun(t, f, stranger, "local-3", 1, now.Add(40*time.Minute), false, changed)
		localRun(t, f, held, "local-4", 9, now.Add(40*time.Minute), false, changed)
		if got := len(localRuns(t, f, assignment)); got != 3 {
			t.Fatalf("runs = %d", got)
		}
		// Local runs are not enforcement attempts.
		if got := attemptsOf(t, f, assignment); len(got) != 0 {
			t.Fatalf("attempts = %v", got)
		}
		view, err := f.service.GetConfigAssignmentDrift(ctx, f.operator, string(assignment.ID))
		if err != nil || len(view.Local) != 1 {
			t.Fatalf("view = %+v, %v", view, err)
		}
		local := view.Local[0]
		if local.HostID != held.HostID || !local.CatalogSuspended || len(local.FailedItems) != 1 || local.FailedItems[0] != "motd" ||
			local.LastRunAt == nil || !local.LastRunAt.Equal(now.Add(30*time.Minute)) {
			t.Fatalf("local = %+v", local)
		}
		// A later good run ends the condition.
		localRun(t, f, held, "local-5", 2, now.Add(45*time.Minute), false, changed)
		view, err = f.service.GetConfigAssignmentDrift(ctx, f.operator, string(assignment.ID))
		if err != nil || view.Local[0].CatalogSuspended || len(view.Local[0].ChangedItems) != 1 {
			t.Fatalf("after a good run = %+v, %v", view.Local, err)
		}
	})
}

func TestLocalRunsKeptPerHostAreBounded(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		catalogFixture(t, f, 1)
		assignment := localAssignment(t, f, nil)
		now := time.Now().UTC().Truncate(time.Second).Add(-3 * time.Hour)
		syncAt(t, f, assignment, now)
		held := catalogsOf(t, f, assignment)[0]
		for i := range resource.MaxLocalRunsPerHost + 3 {
			localRun(t, f, held, fmt.Sprintf("local-%02d", i), 1, now.Add(time.Duration(i)*time.Minute), false)
		}
		runs := localRuns(t, f, assignment)
		if len(runs) != resource.MaxLocalRunsPerHost || runs[len(runs)-1].OperationID != "local-03" {
			t.Fatalf("kept %d, oldest %s", len(runs), runs[len(runs)-1].OperationID)
		}
	})
}

// A catalog an offline agent never got is not sent after it expired: the agent
// that reconnects gets a new revision with a new window.
func TestExpiredCatalogIsNeverSent(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		key := catalogFixture(t, f, 1)
		assignment := localAssignment(t, f, nil)
		now := time.Now().UTC().Truncate(time.Second)
		syncAt(t, f, assignment, now)
		first, err := f.service.ConfigCatalogService.catalogs.GetConfigCatalog(context.Background(), assignment.WorkspaceID, assignment.ID,
			catalogsOf(t, f, assignment)[0].HostID)
		if err != nil {
			t.Fatal(err)
		}
		reconnect := first.ExpiresAt.Add(time.Hour)
		if stale := queued(t, f, reconnect); len(stale) != 0 {
			t.Fatalf("expired commands are still due: %+v", stale)
		}
		syncAt(t, f, assignment, reconnect)
		commands := queued(t, f, reconnect)
		if len(commands) != 1 || commands[0].Type != resource.AgentCommandCatalogInstall {
			t.Fatalf("on reconnect = %+v", commands)
		}
		sent := openCatalog(t, key, &resource.ConfigCatalog{Envelope: commands[0].Input})
		if sent.Revision != 2 || sent.ValidateAt("agent-1", string(first.HostID), reconnect) != nil {
			t.Fatalf("sent = %+v", sent)
		}
		expired := openCatalog(t, key, first)
		if err := expired.ValidateAt("agent-1", string(first.HostID), reconnect); err == nil {
			t.Fatal("the first catalog is still valid")
		}
	})
}

// A paused Host that is offline past the catalog's expiry is sent no removal:
// the catalog stopped on its own.
func TestExpiredCatalogNeedsNoRemoval(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	catalogFixture(t, f, 1)
	assignment := localAssignment(t, f, nil)
	now := time.Now().UTC().Truncate(time.Second)
	syncAt(t, f, assignment, now)
	later := now.Add(2 * time.Hour)
	if _, err := f.service.PauseConfigEnforcement(context.Background(), f.operator, "local", resource.PauseSuppression, "", later, later.Add(time.Hour), "incident"); err != nil {
		t.Fatal(err)
	}
	syncAt(t, f, assignment, later.Add(time.Second))
	if got := queued(t, f, later.Add(time.Second)); len(got) != 0 {
		t.Fatalf("commands = %+v", got)
	}
}

// signedReads counts the signed catalogs read from the store.
type signedReads struct {
	resource.ConfigCatalogRepository
	n int
}

func (r *signedReads) GetConfigCatalog(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, hostID resource.ID) (*resource.ConfigCatalog, error) {
	c, err := r.ConfigCatalogRepository.GetConfigCatalog(ctx, workspaceID, assignmentID, hostID)
	if c != nil && len(c.Envelope) > 0 {
		r.n++
	}
	return c, err
}

func (r *signedReads) ListConfigCatalogs(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID) ([]resource.ConfigCatalog, error) {
	list, err := r.ConfigCatalogRepository.ListConfigCatalogs(ctx, workspaceID, assignmentID)
	for i := range list {
		if len(list[i].Envelope) > 0 {
			r.n++
		}
	}
	return list, err
}

// A signed catalog is large, so it is read only to be sent again (145.34).
func TestSignedCatalogIsReadOnlyToSendIt(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		key := catalogFixture(t, f, 1)
		assignment := localAssignment(t, f, nil)
		reads := &signedReads{ConfigCatalogRepository: f.service.ConfigCatalogService.catalogs}
		setDependency(t, f.service, "catalogs", reads)
		now := time.Now().UTC().Truncate(time.Second)
		syncAt(t, f, assignment, now)
		syncAt(t, f, assignment, now.Add(time.Minute))
		if _, err := f.service.GetConfigAssignmentDrift(context.Background(), f.operator, string(assignment.ID)); err != nil {
			t.Fatal(err)
		}
		if reads.n != 0 {
			t.Fatalf("read %d signed catalogs without sending one", reads.n)
		}
		// The install never reached the agent: the same catalog is sent again.
		again := now.Add(6 * time.Minute)
		syncAt(t, f, assignment, again)
		commands := queued(t, f, again)
		if len(commands) != 1 || reads.n != 1 {
			t.Fatalf("sent %d, read %d signed catalogs", len(commands), reads.n)
		}
		if sent := openCatalog(t, key, &resource.ConfigCatalog{Envelope: commands[0].Input}); sent.Revision != 1 || !sent.IssuedAt.Equal(now) {
			t.Fatalf("sent = %+v", sent)
		}
	})
}
