package store_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A rollout is stored with its batches fixed, and an assignment has at most one
// unfinished rollout and no apply beside it (ADR-085).
func testConfigRollouts(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := f.newWorkspace(t, "rollouts")
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	rollouts := f.stores.ResourceHosts.(resource.ConfigRolloutRepository)
	now := time.Now().UTC()

	profile, revision, err := resource.NewAccessProfile(ws, "rollout-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "rollout-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	var targets []resource.OperationTargetSpec
	for _, name := range []string{"rollout-a", "rollout-b", "rollout-c"} {
		host, err := resource.NewHost(ws, 0, name, nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision})
	}
	configuration := createConfiguration(t, repository, ws, "rollout-config")
	assignment, err := resource.NewConfigAssignment(ws, "rollout-assignment", resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
		Targets: domain.TargetRule{All: true}, MaxTargets: 5}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	planID, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	plan := &resource.ConfigPlan{ID: planID, WorkspaceID: ws, AssignmentID: assignment.ID, AssignmentVersion: assignment.ResourceVersion,
		ConfigurationID: configuration.ID, Revision: 1, CreatedAt: now}
	changes := map[resource.ID][]resource.ConfigRolloutItem{}
	for _, target := range targets {
		plan.Hosts = append(plan.Hosts, resource.ConfigPlanHost{Target: target})
		changes[target.HostID] = []resource.ConfigRolloutItem{{ID: "motd", Fingerprint: "seen"}}
	}
	if err := repository.CreateConfigPlan(ctx, plan, nil, nil); err != nil {
		t.Fatal(err)
	}
	build := func() *resource.ConfigRollout {
		t.Helper()
		rollout, err := resource.NewConfigRollout(assignment, plan, changes, resource.ConfigRolloutSettings{BatchSize: 2, FailureThreshold: 2},
			resource.ActorRef{UserID: 7, APITokenID: 3}, []string{"prod"}, now)
		if err != nil {
			t.Fatal(err)
		}
		return rollout
	}
	apply := func() *resource.Operation {
		t.Helper()
		op, err := resource.NewOperation(ws, resource.ActorRef{UserID: 7}, resource.OperationSpec{Targets: targets[:1],
			Task: resource.ExecTask([]string{"/bin/true"}, false, 30), Concurrency: 1}, now)
		if err != nil {
			t.Fatal(err)
		}
		return op
	}

	// An unfinished apply refuses a rollout.
	running := apply()
	if err := repository.CreateConfigApply(ctx, plan, []*resource.Operation{running}, nil); err != nil {
		t.Fatal(err)
	}
	if err := rollouts.CreateConfigRollout(ctx, plan, build()); !errors.Is(err, resource.ErrConfigApplyInProgress) ||
		errors.Is(err, resource.ErrConfigRolloutInProgress) {
		t.Fatalf("rollout beside an apply = %v", err)
	}
	if _, err := f.stores.DB.ExecContext(ctx, f.pick(`UPDATE operations SET state=? WHERE id=?`, `UPDATE operations SET state=$1 WHERE id=$2`),
		string(resource.OperationSucceeded), string(running.ID)); err != nil {
		t.Fatal(err)
	}

	stale := *plan
	stale.AssignmentVersion++
	if err := rollouts.CreateConfigRollout(ctx, &stale, build()); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("changed assignment = %v", err)
	}
	released := build()
	released.ReleasedBatch = 1
	if err := rollouts.CreateConfigRollout(ctx, plan, released); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("already released = %v", err)
	}

	events := countRows(t, f, `SELECT COUNT(*) FROM audit_events`)
	rollout := build()
	if err := rollout.RequireApproval(now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := rollouts.CreateConfigRollout(ctx, plan, rollout); err != nil {
		t.Fatal(err)
	}
	if got := countRows(t, f, `SELECT COUNT(*) FROM audit_events`); got != events+1 {
		t.Fatalf("audit events = %d, want %d", got, events+1)
	}
	got, err := rollouts.GetConfigRollout(ctx, ws, rollout.ID)
	if err != nil || !reflect.DeepEqual(got, rollout) {
		t.Fatalf("get = %+v, %v; want %+v", got, err, rollout)
	}
	if _, err := rollouts.GetConfigRollout(ctx, 1, rollout.ID); !errors.Is(err, resource.ErrConfigRolloutNotFound) {
		t.Fatalf("another workspace = %v", err)
	}

	if err := rollouts.CreateConfigRollout(ctx, plan, build()); !errors.Is(err, resource.ErrConfigRolloutInProgress) {
		t.Fatalf("second rollout = %v", err)
	}
	if err := repository.CreateConfigApply(ctx, plan, []*resource.Operation{apply()}, nil); !errors.Is(err, resource.ErrConfigRolloutInProgress) {
		t.Fatalf("apply beside a rollout = %v", err)
	}

	// A finished rollout holds nothing back.
	if _, err := f.stores.DB.ExecContext(ctx, f.pick(`UPDATE config_rollouts SET state=? WHERE id=?`, `UPDATE config_rollouts SET state=$1 WHERE id=$2`),
		string(resource.RolloutAborted), string(rollout.ID)); err != nil {
		t.Fatal(err)
	}
	if err := rollouts.CreateConfigRollout(ctx, plan, build()); err != nil {
		t.Fatalf("rollout after an aborted one = %v", err)
	}

	if err := repository.DeleteConfigAssignment(ctx, ws, assignment.ID, assignment.ResourceVersion); err != nil {
		t.Fatalf("delete an assignment with rollouts = %v", err)
	}
	if _, err := rollouts.GetConfigRollout(ctx, ws, rollout.ID); !errors.Is(err, resource.ErrConfigRolloutNotFound) {
		t.Fatalf("rollout of a deleted assignment = %v", err)
	}
}
