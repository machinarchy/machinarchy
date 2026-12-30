package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// What a role in one environment opens follows the Hosts and the role as they
// are at the time of the request (ADR-131 §2).

// move puts a host into another environment, as the owner.
func (f *envFixture) move(t *testing.T, host resource.ID, environment int) {
	t.Helper()
	revision, generation, spec := hostRevision(t, f, host)
	if err := f.service.UpdateHostInEnvironment(context.Background(), f.owner, host, revision, generation, environment, spec); err != nil {
		t.Fatal(err)
	}
}

// checkWork checks that the run's arguments, output and export, and the plan's
// changes, are all open to who, or all closed.
func checkWork(t *testing.T, f *envFixture, who domain.Principal, run *resource.Operation, plan *ConfigPlanView, want bool) {
	t.Helper()
	ctx := context.Background()
	op, err := f.service.GetOperation(ctx, who, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(op.Spec.Task.Argv()) != 0; got != want {
		t.Errorf("arguments shown = %v, want %v", got, want)
	}
	_, outputErr := f.service.TargetOutput(ctx, who, run.ID, run.Spec.Targets[0].HostID, resource.StreamStdout, 0)
	_, exportErr := f.service.ExportOperation(ctx, who, run.ID)
	if errors.Is(exportErr, resource.ErrOperationNotFinished) {
		exportErr = nil
	}
	for what, err := range map[string]error{"output": outputErr, "export": exportErr} {
		if want && err != nil || !want && !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s = %v, allowed %v", what, err, want)
		}
	}
	read, err := f.service.GetConfigPlan(ctx, who, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := read.Hash != "" && len(read.Hosts[0].Items[0].Changes) != 0; got != want {
		t.Errorf("the plan shows its changes = %v, want %v", got, want)
	}
}

func TestEnvironmentWorkFollowsHostsAndRoles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, change := range map[string]func(*testing.T, *envFixture) domain.Principal{
		"the host moves to production": func(t *testing.T, f *envFixture) domain.Principal {
			f.move(t, f.stagingHost, f.production.ID)
			return f.member
		},
		"the role is taken away": func(_ *testing.T, f *envFixture) domain.Principal {
			return f.reader
		},
		"the host is gone": func(t *testing.T, f *envFixture) domain.Principal {
			revision, _, _ := hostRevision(t, f, f.stagingHost)
			if err := f.service.DeleteHost(ctx, f.owner, f.stagingHost, revision); err != nil {
				t.Fatal(err)
			}
			return f.member
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEnvFixture(t)
			run := f.startRun(t, inStaging)
			finishOperation(t, f.managedFixture, run, f.stagingHost) // a busy host cannot be deleted
			plan := f.driftedIn(t, inStaging)
			checkWork(t, f, f.member, run, plan, true)

			who := change(t, f)
			checkWork(t, f, who, run, plan, false)
			// The workspace role covers what is gone or has moved.
			checkWork(t, f, f.operator, run, plan, true)
			if _, err := f.service.ApplyConfigPlan(ctx, who, plan.ID, plan.Hash); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("apply = %v", err)
			}
		})
	}
}

// A plan of hosts in two environments needs the role in both, and nothing is
// skipped.
func TestEnvironmentWorkNeedsEveryEnvironment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	saved := f.saveAssignment(t, inBoth)
	before := queuedIDs(t, f.managedFixture)
	_, err := s.PlanConfigAssignment(ctx, f.member, saved.Name)
	wantMissing(t, "plan over production", err, "production")
	plans, err := s.ListConfigPlans(ctx, f.owner, resource.ConfigPlanListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plans.Items) != 0 || len(queuedIDs(t, f.managedFixture)) != len(before) {
		t.Fatalf("a refused plan was stored or sent: %+v", plans.Items)
	}
}

// A new version moves no assignment and no server.
func TestPublishingWithARoleMovesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	saved := f.saveAssignment(t, inProduction)
	before := len(queuedIDs(t, f.managedFixture))
	if _, err := s.PublishConfigurationRevision(ctx, f.member, saved.ConfigurationID, 1, fileDocument("issue"), nil, nil, false); err != nil {
		t.Fatal(err)
	}
	after, err := s.GetConfigAssignment(ctx, f.owner, saved.Name)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != 1 || after.ResourceVersion != saved.ResourceVersion || len(queuedIDs(t, f.managedFixture)) != before {
		t.Fatalf("publishing moved something: %+v", after)
	}
	if err := s.DeleteConfiguration(ctx, f.member, saved.ConfigurationID, 2); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("delete by a member = %v", err)
	}
}

// An apply that waits for approval is not started for somebody who can no
// longer apply it.
func TestWaitingApplyOfSomebodyWhoLostTheRole(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, lose := range map[string]bool{"keeps the role": false, "loses the role": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEnvFixture(t)
			s := f.service
			setDependency(t, s, "memberRoles", f.stores.Users)
			if err := f.stores.Users.SetMemberEnvironmentRole(ctx, f.member.WorkspaceID, f.member.UserID, f.staging.ID, domain.RoleOperator); err != nil {
				t.Fatal(err)
			}
			plan := f.driftedIn(t, inStaging)
			s.approval.Programs = []string{"config.apply"}
			s.approval.TTL = time.Hour
			applied, err := s.ApplyConfigPlan(ctx, f.member, plan.ID, plan.Hash)
			if err != nil {
				t.Fatal(err)
			}
			if lose {
				if err := f.stores.Users.ClearMemberEnvironmentRole(ctx, f.member.WorkspaceID, f.member.UserID, f.staging.ID); err != nil {
					t.Fatal(err)
				}
			}
			_, err = s.ApproveOperation(ctx, f.owner, applied.Hosts[0].OperationID)
			if lose && !errors.Is(err, resource.ErrConfigPlanNotApplicable) || !lose && err != nil {
				t.Fatalf("approve = %v", err)
			}
		})
	}
}

// Being the last saver does not stand in for the role when the rule matches
// Hosts (ADR-131 §2): it takes back what the owner stopped.
func TestPausingByTheLastSaverNeedsTheRole(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, change := range map[string]func(*testing.T, *envFixture) domain.Principal{
		"the host moved to production": func(t *testing.T, f *envFixture) domain.Principal {
			f.move(t, f.stagingHost, f.production.ID)
			return f.member
		},
		"the role was taken away": func(_ *testing.T, f *envFixture) domain.Principal {
			// Still an operator somewhere, but not where the host is.
			who := f.reader
			who.EnvironmentRoles = map[int]domain.Role{f.production.ID: domain.RoleOperator}
			return who
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEnvFixture(t)
			s := f.service
			saved := savedByMember(t, f, domain.TargetRule{Include: []string{"staging-1"}})
			until := time.Now().Add(time.Hour)
			pause := func(who domain.Principal) (*resource.ConfigEnforcementPause, error) {
				return s.PauseConfigEnforcement(ctx, who, saved.Name, resource.PauseSuppression, "", time.Time{}, until, "freeze")
			}
			held, err := pause(f.owner)
			if err != nil {
				t.Fatal(err)
			}
			who := change(t, f)
			if _, err := pause(who); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("pause = %v, want permission denied", err)
			}
			if err := s.ResumeConfigEnforcement(ctx, who, saved.Name, string(held.ID)); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("resume = %v, want permission denied", err)
			}
			open, err := s.ListConfigEnforcementPauses(ctx, f.owner, saved.Name)
			if err != nil || len(open) != 1 || open[0].ID != held.ID {
				t.Fatalf("the owner's pause = %+v, %v", open, err)
			}
		})
	}
}

// A rule that matches nothing acts nowhere, so its last saver needs the role in
// one environment only. That is so for a selector without a match and for a
// named Host that is gone.
func TestPausingAnAssignmentThatMatchesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, rule := range map[string]domain.TargetRule{
		"a selector":   {Selector: "environment=staging"},
		"a named host": {Include: []string{"staging-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEnvFixture(t)
			s := f.service
			saved := savedByMember(t, f, rule)
			revision, _, _ := hostRevision(t, f, f.stagingHost)
			if err := s.DeleteHost(ctx, f.owner, f.stagingHost, revision); err != nil {
				t.Fatal(err)
			}
			held, err := s.PauseConfigEnforcement(ctx, f.member, saved.Name, resource.PauseSuppression, "", time.Time{}, time.Now().Add(time.Hour), "freeze")
			if err != nil {
				t.Fatal(err)
			}
			// Only the last saver: with no Host to ask about, a role in one
			// environment opens nothing to anybody else.
			other := f.member
			other.UserID = f.operator.UserID
			other.Role = domain.RoleReader
			if err := s.ResumeConfigEnforcement(ctx, other, saved.Name, string(held.ID)); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Errorf("resume by another member = %v, want permission denied", err)
			}
			if err := s.ResumeConfigEnforcement(ctx, f.member, saved.Name, string(held.ID)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// savedByMember is an assignment of rule that the member with a role in staging
// saved last.
func savedByMember(t *testing.T, f *envFixture, rule domain.TargetRule) *resource.ConfigAssignment {
	t.Helper()
	saved := f.saveAssignment(t, inStaging)
	spec := saved.ConfigAssignmentSpec
	spec.Targets = rule
	updated, err := f.service.UpdateConfigAssignment(context.Background(), f.member, saved.ID, saved.ResourceVersion, spec, "")
	if err != nil {
		t.Fatal(err)
	}
	return updated
}

// A rule that cannot be resolved is not a rule that matches nothing: its group
// was deleted, so which Hosts it acted on is not known.
func TestPausingAnAssignmentThatCannotBeResolvedNeedsTheRole(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	group, err := s.CreateHostGroup(ctx, f.owner, "staged", resource.HostGroupSpec{Selector: "environment=staging"})
	if err != nil {
		t.Fatal(err)
	}
	saved := savedByMember(t, f, domain.TargetRule{Groups: []string{group.Name}})
	pause := func(who domain.Principal) error {
		_, err := s.PauseConfigEnforcement(ctx, who, saved.Name, resource.PauseSuppression, "", time.Time{}, time.Now().Add(time.Hour), "freeze")
		return err
	}
	if err := s.DeleteHostGroup(ctx, f.owner, group.ID, group.Revision); err != nil {
		t.Fatal(err)
	}
	if err := pause(f.member); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("last saver with a role in one environment = %v, want permission denied", err)
	}
	// Whoever has the role in the workspace can still stop it.
	if err := pause(f.owner); err != nil {
		t.Errorf("owner = %v", err)
	}
}
