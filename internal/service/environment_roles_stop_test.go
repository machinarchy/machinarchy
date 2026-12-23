package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Whoever started a run can stop it; anyone else needs rights where it acts
// now (ADR-112 §3).
func TestStarterCancelsTheirOwnOperation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	mine, err := s.SubmitOperation(ctx, f.member, []resource.ID{f.stagingHost}, run("sleep", "60"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.CancelOperation(ctx, f.member, mine.ID)
	if err != nil || !got.Status.CancelAsked {
		t.Fatalf("starter cancel = %+v, %v", got, err)
	}
	if got.Spec.Task.Argv() != nil {
		t.Fatalf("a member without the workspace right saw the arguments: %v", got.Spec.Task.Argv())
	}
	if again, err := s.CancelOperation(ctx, f.member, mine.ID); err != nil || !again.Status.CancelAsked {
		t.Fatalf("second cancel = %+v, %v", again, err)
	}

	// Another staging-only operator cannot touch a run that also covers production.
	wide, err := s.SubmitOperation(ctx, f.operator, []resource.ID{f.stagingHost, f.productionHost}, run("sleep", "60"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CancelOperation(ctx, f.member, wide.ID)
	wantMissing(t, "cancel of a run over production", err, "production")
	if _, err = s.CancelOperation(ctx, f.reader, mine.ID); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("a reader cancelled = %v", err)
	}
	if _, err = s.CancelOperation(ctx, f.operator, wide.ID); err != nil {
		t.Fatalf("workspace operator = %v", err)
	}

	// A member whose role was removed cannot stop their own run.
	lost := f.member
	lost.EnvironmentRoles = nil
	if _, err = s.CancelOperation(ctx, lost, mine.ID); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("a member without a role cancelled = %v", err)
	}
}

func TestStarterPausesAbortsAndNeedsRightsToResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	setDependency(t, s, "identities", f.stores.Access)
	if _, err := s.CreateWorkflow(ctx, f.operator, "maintain", []byte(twoSteps)); err != nil {
		t.Fatal(err)
	}
	start := func(who domain.Principal, hosts ...resource.ID) *resource.WorkflowRun {
		t.Helper()
		r, err := s.StartWorkflowRun(ctx, who, "maintain", resource.WorkflowRunSettings{HostIDs: hosts, BatchSize: 1, FailureThreshold: 1})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	existing, err := s.GetHost(ctx, f.owner, f.stagingHost)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateHostInEnvironment(ctx, f.owner, f.staging.ID, "staging-2", nil, existing.Spec)
	if err != nil {
		t.Fatal(err)
	}
	mine := start(f.member, f.stagingHost)
	wide := start(f.operator, other.Metadata.ID, f.productionHost)

	paused, err := s.PauseWorkflowRun(ctx, f.member, mine.ID)
	if err != nil || paused.State != resource.WorkflowRunPaused {
		t.Fatalf("starter pause = %+v, %v", paused, err)
	}
	_, err = s.PauseWorkflowRun(ctx, f.member, wide.ID)
	wantMissing(t, "pause of a run over production", err, "production")
	_, err = s.AbortWorkflowRun(ctx, f.member, wide.ID)
	wantMissing(t, "abort of a run over production", err, "production")

	// A member whose role was removed cannot resume (or pause) any more.
	lost := f.member
	lost.EnvironmentRoles = nil
	if _, err = s.ResumeWorkflowRun(ctx, lost, mine.ID); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("resume without a role = %v", err)
	}
	// Having started the run is not enough to resume it where the role is gone.
	elsewhere := f.member
	elsewhere.EnvironmentRoles = map[int]domain.Role{f.production.ID: domain.RoleOperator}
	_, err = s.ResumeWorkflowRun(ctx, elsewhere, mine.ID)
	wantMissing(t, "resume without the role of the hosts", err, "staging")
	if resumed, err := s.ResumeWorkflowRun(ctx, f.member, mine.ID); err != nil || resumed.State != resource.WorkflowRunRunning {
		t.Fatalf("resume with the role = %+v, %v", resumed, err)
	}
	if aborted, err := s.AbortWorkflowRun(ctx, f.member, mine.ID); err != nil || aborted.State != resource.WorkflowRunAborted {
		t.Fatalf("starter abort = %+v, %v", aborted, err)
	}
	if _, err = s.AbortWorkflowRun(ctx, f.member, mine.ID); !errors.Is(err, resource.ErrWorkflowRunRefused) {
		t.Fatalf("abort of a finished run = %v", err)
	}
	if aborted, err := s.AbortWorkflowRun(ctx, f.operator, wide.ID); err != nil || aborted.State != resource.WorkflowRunAborted {
		t.Fatalf("workspace operator abort = %+v, %v", aborted, err)
	}
}
