package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// requestRollout starts a rollout of n Hosts through the service, as the
// operator, and returns the apply answer.
func requestRollout(t *testing.T, f *managedFixture, n int, settings resource.ConfigRolloutSettings) *ConfigApplyView {
	t.Helper()
	setDependency(t, f.service, "identities", f.stores.Access)
	approvalHosts(t, f, n)
	configuration, err := f.service.CreateConfiguration(context.Background(), f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, n)
	spec.Targets = domain.TargetRule{All: true}
	if _, err := f.service.CreateConfigAssignment(context.Background(), f.operator, "motd", spec, ""); err != nil {
		t.Fatal(err)
	}
	plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
	apply, err := f.service.StartConfigRollout(context.Background(), f.operator, plan.ID, plan.Hash, settings)
	if err != nil {
		t.Fatal(err)
	}
	return apply
}

// The exit check of vision G1: a 100-Host rollout pauses at the threshold,
// reports every batch and leaves the later ones untouched.
func TestConfigRolloutOfAHundredHostsPausesAtTheThreshold(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		apply := requestRollout(t, f, 100, resource.ConfigRolloutSettings{BatchSize: 10, FailureThreshold: 5})
		id := apply.RolloutID
		if id == "" || apply.State != ConfigApplyPending || len(apply.Hosts) != 0 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("started = %+v", apply)
		}
		now := time.Now()
		rollout, _ := stepRollout(t, f, id, now)
		finishBatch(t, f, rollout, resource.TargetSucceeded)
		rollout, _ = stepRollout(t, f, id, now)
		// Between batches the apply is not complete.
		finishBatch(t, f, rollout, resource.TargetFailed)
		stepRollout(t, f, id, now)

		view, err := f.service.GetConfigRollout(ctx, f.reader, id)
		if err != nil {
			t.Fatal(err)
		}
		if view.State != resource.RolloutPaused || view.Reason == "" || view.ReleasedBatch != 2 || view.TotalFailures != 10 ||
			len(view.Batches) != 10 || len(view.Hosts) != 100 {
			t.Fatalf("view = %+v", view)
		}
		for i, batch := range view.Batches {
			want := resource.ConfigRolloutBatch{Number: i + 1, State: resource.RolloutBatchPending, Hosts: 10}
			switch i {
			case 0:
				want.State, want.Succeeded = resource.RolloutBatchFinished, 10
			case 1:
				want.State, want.Failed = resource.RolloutBatchFinished, 10
			}
			if batch != want {
				t.Errorf("batch %d = %+v, want %+v", i+1, batch, want)
			}
		}
		for _, host := range view.Hosts[20:] {
			if host.State != resource.RolloutHostPending || host.OperationID != "" {
				t.Fatalf("a later Host was touched: %+v", host)
			}
		}
		// The apply covers both batches, and stays pending while paused.
		read, err := f.service.GetConfigApply(ctx, f.reader, apply.PlanID)
		if err != nil || read.RolloutID != id || read.State != ConfigApplyPending || len(read.Hosts) != 20 {
			t.Fatalf("apply = %+v, %v", read, err)
		}

		if _, err := f.service.ResumeConfigRollout(ctx, f.reader, id); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("a reader resumed: %v", err)
		}
		resumed, err := f.service.ResumeConfigRollout(ctx, f.owner, id)
		if err != nil || resumed.State != resource.RolloutRunning || resumed.Failures != 0 || resumed.TotalFailures != 10 ||
			resumed.Actor.UserID != f.owner.UserID {
			t.Fatalf("resumed = %+v, %v", resumed, err)
		}
		if rollout, _ = stepRollout(t, f, id, now); rollout.ReleasedBatch != 3 {
			t.Fatalf("after resume = %+v", rollout)
		}
		if paused, err := f.service.PauseConfigRollout(ctx, f.operator, id); err != nil || paused.State != resource.RolloutPaused {
			t.Fatalf("paused = %+v, %v", paused, err)
		}
		if _, err := f.service.PauseConfigRollout(ctx, f.operator, id); !errors.Is(err, resource.ErrConfigRolloutRefused) {
			t.Fatalf("paused twice: %v", err)
		}
		aborted, err := f.service.AbortConfigRollout(ctx, f.operator, id)
		if err != nil || aborted.State != resource.RolloutAborted {
			t.Fatalf("aborted = %+v, %v", aborted, err)
		}
		if _, err := f.service.ResumeConfigRollout(ctx, f.operator, id); !errors.Is(err, resource.ErrConfigRolloutRefused) {
			t.Fatalf("resumed an aborted rollout: %v", err)
		}
		for action, want := range map[string]int{domain.AuditConfigAssignmentRolloutCreated: 1, domain.AuditConfigAssignmentRolloutPaused: 2,
			domain.AuditConfigAssignmentRolloutResumed: 1, domain.AuditConfigAssignmentRolloutAborted: 1} {
			if events := auditActions(t, f, action); len(events) != want {
				t.Errorf("%s events = %d, want %d", action, len(events), want)
			}
		}
	})
}

func TestConfigRolloutApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	held := func(t *testing.T) (*managedFixture, resource.ID) {
		f := newManagedFixture(t)
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1})
		// Batches of one do not avoid a policy that counts both Hosts.
		id := requestRollout(t, f, 2, resource.ConfigRolloutSettings{BatchSize: 1}).RolloutID
		if rollout, _ := stepRollout(t, f, id, time.Now()); rollout.State != resource.RolloutPendingApproval || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("rollout = %+v", rollout)
		}
		return f, id
	}

	t.Run("approve", func(t *testing.T) {
		f, id := held(t)
		if _, err := f.service.ApproveConfigRollout(ctx, f.operator, id, 1); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("an operator approved: %v", err)
		}
		view, err := f.service.ApproveConfigRollout(ctx, f.owner, id, 1)
		if err != nil || view.State != resource.RolloutRunning || view.Approval.DecidedByUserID != f.owner.UserID {
			t.Fatalf("approved = %+v, %v", view, err)
		}
		if rollout, _ := stepRollout(t, f, id, time.Now()); rollout.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 1 {
			t.Fatalf("rollout = %+v", rollout)
		}
		if len(auditActions(t, f, domain.AuditConfigAssignmentRolloutApproved)) != 1 {
			t.Error("approval was not audited")
		}
	})

	t.Run("reject", func(t *testing.T) {
		f, id := held(t)
		view, err := f.service.RejectConfigRollout(ctx, f.owner, id, 1)
		if err != nil || view.State != resource.RolloutAborted {
			t.Fatalf("rejected = %+v, %v", view, err)
		}
		if _, err := f.service.ApproveConfigRollout(ctx, f.owner, id, 1); !errors.Is(err, resource.ErrNotPendingApproval) {
			t.Fatalf("approved after rejecting: %v", err)
		}
		if len(auditActions(t, f, domain.AuditConfigAssignmentRolloutRejected)) != 1 {
			t.Error("rejection was not audited")
		}
	})

	t.Run("not by whoever started it", func(t *testing.T) {
		f, id := held(t)
		self := f.owner
		self.UserID = f.operator.UserID
		if _, err := f.service.ApproveConfigRollout(ctx, self, id, 1); !errors.Is(err, resource.ErrSelfApproval) {
			t.Fatalf("self approval: %v", err)
		}
	})
}

// Resume checks approval and protected environments again.
func TestConfigRolloutResumeFailsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	paused := func(t *testing.T) (*managedFixture, resource.ID) {
		f := newManagedFixture(t)
		id := requestRollout(t, f, 2, resource.ConfigRolloutSettings{BatchSize: 1}).RolloutID
		if _, err := f.service.PauseConfigRollout(ctx, f.operator, id); err != nil {
			t.Fatal(err)
		}
		return f, id
	}

	t.Run("the policy now requires approval", func(t *testing.T) {
		f, id := paused(t)
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1})
		if _, err := f.service.ResumeConfigRollout(ctx, f.operator, id); !errors.Is(err, resource.ErrConfigRolloutRefused) {
			t.Fatalf("resume = %v", err)
		}
	})

	t.Run("a Host is now protected", func(t *testing.T) {
		f, id := paused(t)
		prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod", Protected: true}
		if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
			t.Fatal(err)
		}
		view, err := f.service.GetConfigRollout(ctx, f.operator, id)
		if err != nil {
			t.Fatal(err)
		}
		host, err := f.stores.ResourceHosts.GetHost(ctx, f.owner.WorkspaceID, view.Hosts[1].HostID)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{
			WorkspaceID:      f.owner.WorkspaceID,
			ID:               host.Metadata.ID,
			ExpectedRevision: host.Metadata.Revision,
			Name:             host.Metadata.Name,
			EnvironmentID:    prod.ID,
			Labels:           host.Metadata.Labels,
			Now:              time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
		var protected *domain.ProtectedEnvironmentError
		if _, err := f.service.ResumeConfigRollout(ctx, f.operator, id); !errors.As(err, &protected) {
			t.Fatalf("unconfirmed resume = %v", err)
		}
		if _, err := f.service.ResumeConfigRollout(domain.WithConfirmedEnvironments(ctx, []string{"prod"}), f.operator, id); err != nil {
			t.Fatalf("confirmed resume = %v", err)
		}
	})
}
