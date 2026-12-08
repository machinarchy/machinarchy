package service

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// observedPlan plans the assignment and answers each Host's observation.
func observedPlan(t *testing.T, f *managedFixture, name string, answer func(resource.ID) []configv1.ItemResult) *ConfigPlanView {
	t.Helper()
	ctx := context.Background()
	plan, err := f.service.PlanConfigAssignment(ctx, f.operator, name)
	if err != nil {
		t.Fatal(err)
	}
	done := map[resource.ID]bool{}
	for _, host := range plan.Hosts {
		if id := host.OperationID; id != "" && !done[id] {
			done[id] = true
			finishObserve(t, f, id, func(hostID resource.ID) (resource.TargetState, resource.TargetResult) {
				return answerWith(answer(hostID)...)(hostID)
			})
		}
	}
	read, err := f.service.GetConfigPlan(ctx, f.operator, plan.ID)
	if err != nil || read.State != ConfigPlanComplete {
		t.Fatalf("plan = %+v, %v", read, err)
	}
	return read
}

func compliant(id string) configv1.ItemResult {
	return configv1.ItemResult{ID: id, Type: configv1.TypeFile, Status: configv1.StatusCompliant, Fingerprint: "sha256:" + strings.Repeat("c", 64)}
}

func applyInput(t *testing.T, f *managedFixture, id resource.ID) configv1.TaskInput {
	t.Helper()
	op, err := f.stores.Operations.GetOperation(context.Background(), f.owner.WorkspaceID, id)
	if err != nil {
		t.Fatal(err)
	}
	if op.Spec.Task.Name != agentv1.TaskConfigApply {
		t.Fatalf("task = %s", op.Spec.Task.Name)
	}
	input, err := configv1.DecodeTaskInput(op.Spec.Task.Input, true)
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func TestConfigApply(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 2)
		assign(t, f, "motd", domain.TargetRule{All: true}, "issue", "motd")
		answer := func(resource.ID) []configv1.ItemResult {
			return []configv1.ItemResult{compliant("issue"), drifted("motd")}
		}

		pending, err := s.PlanConfigAssignment(ctx, f.operator, "motd")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApplyConfigPlan(ctx, f.operator, pending.ID, "sha256:x"); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("apply of a pending plan = %v", err)
		}
		finishObserve(t, f, pending.Hosts[0].OperationID, answerWith(answer("")...))
		plan, err := s.GetConfigPlan(ctx, f.operator, pending.ID)
		if err != nil {
			t.Fatal(err)
		}
		observed := planInput(t, f, plan.Hosts[0].OperationID)

		for name, principal := range map[string]domain.Principal{"reader": f.reader, "nobody": {}} {
			if _, err := s.ApplyConfigPlan(ctx, principal, plan.ID, plan.Hash); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("%s apply = %v", name, err)
			}
		}
		for _, hash := range []string{"", "sha256:" + strings.Repeat("0", 64)} {
			if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, hash); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
				t.Errorf("hash %q = %v", hash, err)
			}
		}
		elsewhere := f.owner
		elsewhere.WorkspaceID++
		if _, err := s.ApplyConfigPlan(ctx, elsewhere, plan.ID, plan.Hash); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("other workspace = %v", err)
		}
		if queued := queuedIDs(t, f); len(queued) != 0 {
			t.Fatalf("refused applies queued %v", queued)
		}

		applied, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
		if err != nil {
			t.Fatal(err)
		}
		if len(applied) != 1 || len(applied[0].Spec.Targets) != 2 || !queuedIDs(t, f)[applied[0].ID] {
			t.Fatalf("applied = %+v", applied)
		}
		if strings.Contains(string(applied[0].Spec.Task.Input), "fingerprintKey") {
			t.Error("the apply shows the fingerprint key")
		}
		// Only the drifted item, with the planned fingerprint and key.
		input := applyInput(t, f, applied[0].ID)
		if len(input.Items) != 1 || input.Items[0].ID != "motd" || input.Items[0].Fingerprint != drifted("motd").Fingerprint ||
			!bytes.Equal(input.FingerprintKey, observed.FingerprintKey) {
			t.Fatalf("input = %+v", input.Items)
		}
		if len(auditActions(t, f, domain.AuditConfigAssignmentApplied)) != 1 {
			t.Error("the apply is not audited")
		}
		if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); !errors.Is(err, resource.ErrConfigApplyInProgress) {
			t.Fatalf("second apply = %v", err)
		}
		// A plan may be requested while an apply waits; an apply may not
		// block it.
		next := observedPlan(t, f, "motd", answer)
		if _, err := s.CancelOperation(ctx, f.owner, applied[0].ID); err != nil {
			t.Fatal(err)
		}
		// Once it ended, the same plan may be applied again: the Hosts answer
		// unchanged or stale_plan.
		again, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
		if err != nil || len(again) != 1 {
			t.Fatalf("again = %+v, %v", again, err)
		}
		if _, err := s.CancelOperation(ctx, f.owner, again[0].ID); err != nil {
			t.Fatal(err)
		}

		clean := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult {
			return []configv1.ItemResult{compliant("issue"), compliant("motd")}
		})
		if _, err := s.ApplyConfigPlan(ctx, f.operator, clean.ID, clean.Hash); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("apply with nothing to change = %v", err)
		}

		// Another assignment now manages the same file.
		assign(t, f, "other", domain.TargetRule{All: true}, "motd")
		if _, err := s.ApplyConfigPlan(ctx, f.operator, next.ID, next.Hash); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("apply after a new conflict = %v", err)
		}
		if queued := queuedIDs(t, f); len(queued) != 0 {
			t.Fatalf("refused applies queued %v", queued)
		}
	})
}

func TestConfigApplyRefusesWhatChanged(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 1)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		answer := func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} }

		plan := observedPlan(t, f, "motd", answer)
		host, err := s.GetHost(ctx, f.owner, hosts[0])
		if err != nil {
			t.Fatal(err)
		}
		moved := host.Spec
		moved.AccessTarget.Endpoint = "192.0.2.99:22"
		if err := s.UpdateHost(ctx, f.owner, host.Metadata.ID, host.Metadata.Revision, host.Metadata.Generation, moved); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("apply after a host change = %v", err)
		}

		plan = observedPlan(t, f, "motd", answer)
		set, err := s.PreviewTargets(ctx, f.owner, domain.TargetRule{All: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, assignment.ResourceVersion,
			detect(assignment.ConfigurationID, 1, 5), set.TargetsHash); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("apply after an assignment change = %v", err)
		}
		if queued := queuedIDs(t, f); len(queued) != 0 {
			t.Fatalf("refused applies queued %v", queued)
		}
	})
}

func TestConfigApplyApproval(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		s.SetRunApprovalPolicy(domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		// The Hosts differ, so each gets its own Operation of one target.
		plan := observedPlan(t, f, "motd", func(id resource.ID) []configv1.ItemResult {
			item := drifted("motd")
			if id == hosts[1] {
				item.Fingerprint = "sha256:" + strings.Repeat("b", 64)
			}
			return []configv1.ItemResult{item}
		})
		applied, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
		if err != nil || len(applied) != 2 {
			t.Fatalf("applied = %+v, %v", applied, err)
		}
		for _, op := range applied {
			if op.Status.State != resource.OperationPendingApproval || len(op.Spec.Targets) != 1 {
				t.Fatalf("splitting avoided approval: %+v", op.Status)
			}
		}
		if queued := queuedIDs(t, f); len(queued) != 0 {
			t.Fatalf("held applies queued %v", queued)
		}
		if _, err := s.ApproveOperation(ctx, f.operator, applied[0].ID); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("approval without runs:approve = %v", err)
		}
		approved, err := s.ApproveOperation(ctx, f.owner, applied[0].ID)
		if err != nil || !queuedIDs(t, f)[applied[0].ID] || strings.Contains(string(approved.Spec.Task.Input), "fingerprintKey") {
			t.Fatalf("approved = %+v, %v", approved, err)
		}

		set, err := s.PreviewTargets(ctx, f.owner, domain.TargetRule{All: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, assignment.ResourceVersion,
			detect(assignment.ConfigurationID, 1, 5), set.TargetsHash); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApproveOperation(ctx, f.owner, applied[1].ID); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("approval after an assignment change = %v", err)
		}
		if queuedIDs(t, f)[applied[1].ID] {
			t.Fatal("a stale apply was queued")
		}
		// It can still be rejected.
		if _, err := s.RejectOperation(ctx, f.owner, applied[1].ID); err != nil {
			t.Fatal(err)
		}
	})
}
