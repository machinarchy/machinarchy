package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// storedFixture is envFixture whose stored actors are rebuilt from storage, as
// a firing does, with the member's role in staging stored.
func newStoredEnvFixture(t *testing.T) *envFixture {
	t.Helper()
	f := newEnvFixture(t)
	setDependency(t, f.service, "identities", f.stores.Access)
	setDependency(t, f.service, "memberRoles", f.stores.Users)
	if err := f.stores.Users.SetMemberEnvironmentRole(context.Background(), f.owner.WorkspaceID, f.member.UserID, f.staging.ID, domain.RoleOperator); err != nil {
		t.Fatal(err)
	}
	return f
}

// A schedule saved on an environment role alone fires while the role stands
// and is suspended, naming the environment, once the role is cleared (ADR-111 §6).
func TestStoredScheduleFollowsEnvironmentRole(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStoredEnvFixture(t)
	if err := f.stores.Users.SetMemberEnvironmentRole(ctx, f.owner.WorkspaceID, f.member.UserID, f.production.ID, domain.RoleOperator); err != nil {
		t.Fatal(err)
	}
	f.member.EnvironmentRoles[f.production.ID] = domain.RoleOperator
	schedule, err := f.service.CreateSchedule(ctx, f.member, "nightly", scheduleSpec([]string{"uptime"}, f.stagingHost, f.productionHost), "")
	if err != nil {
		t.Fatal(err)
	}
	fire := func(schedule *resource.Schedule) *resource.ScheduleFiring {
		t.Helper()
		current, err := f.service.GetSchedule(ctx, f.owner, string(schedule.ID))
		if err != nil || current.Status.NextFireAt == nil {
			t.Fatalf("schedule = %+v, %v", current, err)
		}
		firing, err := f.service.FireSchedule(ctx, f.owner.WorkspaceID, schedule.ID, current.Status.NextFireAt.Add(1))
		if err != nil {
			t.Fatal(err)
		}
		return firing
	}
	// Another schedule over staging only keeps running on the role that stays.
	stagingOnly, err := f.service.CreateSchedule(ctx, f.member, "staging", scheduleSpec([]string{"uptime"}, f.stagingHost), "")
	if err != nil {
		t.Fatal(err)
	}
	// Clear the role in production; the member keeps staging.
	if err := f.stores.Users.ClearMemberEnvironmentRole(ctx, f.owner.WorkspaceID, f.member.UserID, f.production.ID); err != nil {
		t.Fatal(err)
	}
	if firing := fire(stagingOnly); firing == nil || firing.Outcome != resource.FiringFired {
		t.Fatalf("staging only = %+v", firing)
	}
	firing := fire(schedule)
	if firing == nil || firing.Outcome != resource.FiringSuspended || !strings.HasPrefix(firing.Reason, "permission_lost") || !strings.Contains(firing.Reason, "production") || strings.Contains(firing.Reason, "staging") {
		t.Fatalf("after clearing the role = %+v", firing)
	}
	after, err := f.service.GetSchedule(ctx, f.owner, string(schedule.ID))
	if err != nil || after.Enabled || after.Status.NextFireAt != nil || !strings.Contains(after.Status.SuspendedReason, "production") {
		t.Fatalf("schedule = %+v, %v", after, err)
	}
}

// A role lowered in one of several environments pauses the work that spans them,
// naming only the environment that is lost.
func TestStoredMissingNamesLostEnvironments(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStoredEnvFixture(t)
	actors := f.service.actorDirectory
	principal, reason, err := actors.storedPrincipal(ctx, f.member.UserID, 0, f.member.WorkspaceID, time.Now())
	if err != nil || reason != "" || principal.EnvironmentRoles[f.staging.ID] != domain.RoleOperator {
		t.Fatalf("principal = %+v, %q, %v", principal, reason, err)
	}
	hosts := []resource.ID{f.stagingHost, f.productionHost}
	missing, err := actors.storedMissing(ctx, principal, hosts, domain.PermissionRunsExecute)
	if err != nil || !strings.Contains(missing, "production") || strings.Contains(missing, "staging") {
		t.Fatalf("missing = %q, %v", missing, err)
	}
	if missing, err = actors.storedMissing(ctx, principal, hosts[:1], domain.PermissionRunsExecute); err != nil || missing != "" {
		t.Fatalf("staging only = %q, %v", missing, err)
	}
	// An owner holds every role everywhere.
	owner, _, err := actors.storedPrincipal(ctx, f.owner.UserID, 0, f.owner.WorkspaceID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if missing, err = actors.storedMissing(ctx, owner, hosts, domain.PermissionRunsExecute); err != nil || missing != "" {
		t.Fatalf("owner = %q, %v", missing, err)
	}
}
