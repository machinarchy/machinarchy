package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testOperationOutputExpiry covers ADR-066: only finished runs older than the
// cutoff lose their output; the run, its state and exit code stay; one audit
// event with counts (no output) is chained; a second sweep does nothing.
func testOperationOutputExpiry(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "expiry-workspace")
	now := time.Now().UTC()
	profile, profileRevision, err := resource.NewAccessProfile(workspaceID, "expiry-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "expiry-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, profileRevision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(workspaceID, 0, "expiry-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	target := resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
		DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: profileRevision.Revision}
	exit := 3
	// run creates an Operation whose target holds output; finishedAt nil leaves it running.
	run := func(finishedAt *time.Time) resource.ID {
		op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
			Targets: []resource.OperationTargetSpec{target}, Task: resource.ExecTask([]string{"env"}, false, 30), Concurrency: 1}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		started, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err = started.Start(now); err != nil {
			t.Fatal(err)
		}
		if err = f.stores.Operations.UpdateOperation(ctx, started, 1); err != nil {
			t.Fatal(err)
		}
		if finishedAt == nil {
			if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
				WorkspaceID: workspaceID,
				OperationID: op.ID,
				HostID:      host.Metadata.ID,
				State:       resource.TargetRunning,
			}); err != nil {
				t.Fatal(err)
			}
			return op.ID
		}
		if err = f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
			WorkspaceID: workspaceID,
			OperationID: op.ID,
			HostID:      host.Metadata.ID,
			State:       resource.TargetFailed,
			Result:      &resource.TargetResult{ExitCode: &exit, Stdout: "TOKEN=secret-value", ErrorClass: "remote_execution_failed"},
		}); err != nil {
			t.Fatal(err)
		}
		loaded, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err = loaded.Finish(resource.OperationFailed, *finishedAt); err != nil {
			t.Fatal(err)
		}
		if err = f.stores.Operations.UpdateOperation(ctx, loaded, loaded.Revision-1); err != nil {
			t.Fatal(err)
		}
		return op.ID
	}
	old, recent := now.Add(-72*time.Hour), now.Add(-time.Hour)
	oldID, recentID, runningID := run(&old), run(&recent), run(nil)

	expirer, ok := f.stores.Operations.(resource.OutputExpirer)
	if !ok {
		t.Fatal("operation store does not implement OutputExpirer")
	}
	if _, err = expirer.ExpireOperationOutput(ctx, now, 0); err == nil {
		t.Fatal("a zero limit was accepted")
	}
	expired, err := expirer.ExpireOperationOutput(ctx, now.Add(-24*time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	if expired.Operations != 1 || expired.Targets != 1 {
		t.Fatalf("expired %+v, want 1 operation and 1 target", expired)
	}
	got := func(id resource.ID) resource.OperationTarget {
		op, err := f.stores.Operations.GetOperation(ctx, workspaceID, id)
		if err != nil {
			t.Fatal(err)
		}
		return op.Status.Targets[0]
	}
	if o := got(oldID); !o.OutputExpired || o.Result == nil || o.Result.Stdout != "" || o.Result.ExitCode == nil || *o.Result.ExitCode != exit ||
		o.State != resource.TargetFailed || o.Result.ErrorClass != "remote_execution_failed" {
		t.Fatalf("old run after expiry: %+v result %+v", o, o.Result)
	}
	if r := got(recentID); r.OutputExpired || r.Result == nil || r.Result.Stdout != "TOKEN=secret-value" {
		t.Fatalf("recent run lost output: %+v result %+v", r, r.Result)
	}
	if r := got(runningID); r.OutputExpired {
		t.Fatalf("running target was expired: %+v", r)
	}
	again, err := expirer.ExpireOperationOutput(ctx, now.Add(-24*time.Hour), 10)
	if err != nil || again.Targets != 0 {
		t.Fatalf("second sweep = %+v, %v; want nothing", again, err)
	}
	// Later, the recent run ages out too.
	if later, err := expirer.ExpireOperationOutput(ctx, now, 10); err != nil || later.Operations != 1 {
		t.Fatalf("sweep with a later cutoff = %+v, %v", later, err)
	}
	events, err := f.stores.Audit.ListAuditEvents(ctx, workspaceID, domain.AuditFilter{Action: domain.AuditOperationOutputExpired})
	if err != nil || len(events) != 2 {
		t.Fatalf("audit events = %d, %v; want 2", len(events), err)
	}
	for _, event := range events {
		for key, value := range event.Details {
			if value == "TOKEN=secret-value" || key == "stdout" {
				t.Fatalf("audit event carries output: %v", event.Details)
			}
		}
	}
	if v, err := f.stores.Audit.VerifyAuditChain(ctx, workspaceID); err != nil || !v.Valid {
		t.Fatalf("audit chain after expiry: %+v, %v", v, err)
	}
}
