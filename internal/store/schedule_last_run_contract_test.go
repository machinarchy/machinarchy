package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// status.lastRun is the schedule's latest run that ended for itself: a run
// that goes on, or that a person cancelled, does not hide an earlier failure.
func testScheduleLastRun(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.Operations.(resource.ScheduleRepository)
	workspace := f.newWorkspace(t, "schedule-last-run")
	now := time.Now().UTC()
	profile, revision, err := resource.NewAccessProfile(workspace, "last-run", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "last-run-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(workspace, 0, "last-run-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	schedule := newSchedule(t, workspace, "nightly", "x")
	if err := repository.CreateSchedule(ctx, schedule); err != nil {
		t.Fatal(err)
	}
	due := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	run := func(day int, state resource.OperationState) resource.ID {
		t.Helper()
		op, err := resource.NewOperation(workspace, resource.ActorRef{UserID: 7}, resource.OperationSpec{
			Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
				DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision}},
			Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 1}, now)
		if err != nil {
			t.Fatal(err)
		}
		scheduledFor := due.AddDate(0, 0, day)
		op.ScheduleID, op.ScheduledFor = schedule.ID, &scheduledFor
		if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		if _, err := f.raw(t).ExecContext(ctx, f.pick(`UPDATE operations SET state=? WHERE id=?`, `UPDATE operations SET state=$1 WHERE id=$2`),
			string(state), string(op.ID)); err != nil {
			t.Fatal(err)
		}
		return op.ID
	}
	expect := func(step string, id resource.ID, state resource.OperationState) {
		t.Helper()
		got, err := repository.GetSchedule(ctx, workspace, "nightly")
		if err != nil {
			t.Fatal(err)
		}
		listed, err := repository.ListSchedules(ctx, workspace, "", 10)
		if err != nil || len(listed) != 1 {
			t.Fatalf("list = %+v, %v", listed, err)
		}
		for _, last := range []*resource.ScheduleRun{got.Status.LastRun, listed[0].Status.LastRun} {
			if id == "" {
				if last != nil {
					t.Fatalf("%s: lastRun = %+v, want none", step, *last)
				}
			} else if last == nil || last.OperationID != id || last.State != state {
				t.Fatalf("%s: lastRun = %+v, want %s %s", step, last, id, state)
			}
		}
	}

	expect("no run", "", "")
	run(0, resource.OperationQueued)
	expect("only an unfinished run", "", "")
	failed := run(1, resource.OperationFailed)
	expect("failed", failed, resource.OperationFailed)
	run(2, resource.OperationRunning)
	run(3, resource.OperationCancelled)
	expect("a running and a cancelled run keep the failure", failed, resource.OperationFailed)
	good := run(4, resource.OperationSucceeded)
	expect("a later good run", good, resource.OperationSucceeded)
}
