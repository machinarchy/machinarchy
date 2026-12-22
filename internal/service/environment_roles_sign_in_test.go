package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// What a person started or saved with an API token stays theirs to stop when
// they are signed in, as ADR-112 §2 and §3 say "whoever".
func TestWorkOfAPersonsTokenIsTheirsToStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	// A run started with the member's token for staging.
	limited := f.member
	limited.EnvironmentRoles = nil
	limited.APITokenID, limited.TokenEnvironments = 78, map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	started, err := s.SubmitOperation(ctx, limited, []resource.ID{f.stagingHost}, run("sleep", "60"))
	if err != nil {
		t.Fatal(err)
	}
	byPerson, err := s.SubmitOperation(ctx, f.member, []resource.ID{f.stagingHost}, run("sleep", "60"))
	if err != nil {
		t.Fatal(err)
	}
	// Work saved with an operator's token; the operator then keeps staging only.
	token := f.operator
	token.APITokenID = 77
	demoted := f.operator
	demoted.Role, demoted.EnvironmentRoles = domain.RoleReader, map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	schedule, err := s.CreateSchedule(ctx, token, "nightly", scheduleSpec([]string{"echo", "hi"}, f.stagingHost), "")
	if err != nil {
		t.Fatal(err)
	}
	configuration, err := s.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, 5)
	spec.Targets = domain.TargetRule{Selector: "environment=staging"}
	assignment, err := s.CreateConfigAssignment(ctx, token, "motd", spec, "")
	if err != nil {
		t.Fatal(err)
	}

	// The host moves to production, where none of them has a role: only who
	// started or saved the work counts.
	host, err := s.GetHost(ctx, f.owner, f.stagingHost)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateHostInEnvironment(ctx, f.owner, f.stagingHost, host.Metadata.Revision, host.Metadata.Generation, f.production.ID, host.Spec); err != nil {
		t.Fatal(err)
	}
	denied := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s = %v, want permission denied", what, err)
		}
	}
	_, err = s.CancelOperation(ctx, demoted, started.ID)
	denied("a colleague cancelling the run", err)
	_, err = s.CancelOperation(ctx, limited, byPerson.ID)
	denied("a limited token cancelling its owner's run", err)
	denied("a colleague deleting the schedule", s.DeleteSchedule(ctx, f.member, schedule.ID, schedule.Revision))
	denied("a colleague deleting the assignment", s.DeleteConfigAssignment(ctx, f.member, assignment.ID, assignment.ResourceVersion))

	if _, err := s.CancelOperation(ctx, f.member, started.ID); err != nil {
		t.Errorf("cancel of a run of their own token = %v", err)
	}
	if err := s.DeleteSchedule(ctx, demoted, schedule.ID, schedule.Revision); err != nil {
		t.Errorf("delete of a schedule of their own token = %v", err)
	}
	if err := s.DeleteConfigAssignment(ctx, demoted, assignment.ID, assignment.ResourceVersion); err != nil {
		t.Errorf("delete of an assignment of their own token = %v", err)
	}
}

type unreadableHosts struct {
	resource.HostStore
	err error
}

func (h unreadableHosts) ListHosts(context.Context, resource.HostListFilter) ([]resource.Host, error) {
	return nil, h.err
}

// A failed read of the stored targets is reported as such, not as a missing
// permission, and changes nothing.
func TestStoredWorkReportsAFailedRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	spec := scheduleSpec([]string{"echo", "hi"})
	spec.Targets, spec.MaxTargets = &domain.TargetRule{Selector: "environment=staging"}, 5
	schedule, err := s.CreateSchedule(ctx, f.operator, "by-rule", spec, "")
	if err != nil {
		t.Fatal(err)
	}
	broken := errors.New("database is gone")
	hosts := s.targetResolver.hosts
	s.targetResolver.hosts = unreadableHosts{HostStore: hosts, err: broken}
	if err := s.DeleteSchedule(ctx, f.member, schedule.ID, schedule.Revision); !errors.Is(err, broken) || errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("delete while hosts cannot be read = %v", err)
	}
	s.targetResolver.hosts = hosts
	if _, err := s.GetSchedule(ctx, f.owner, string(schedule.ID)); err != nil {
		t.Fatalf("schedule after the failed read = %v", err)
	}
}
