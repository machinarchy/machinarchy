package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type firingFixture struct {
	*managedFixture
	hosts []resource.ID
}

func newFiringFixture(t *testing.T, hosts int) *firingFixture {
	t.Helper()
	f := newManagedFixture(t)
	setDependency(t, f.service, "identities", f.stores.Access)
	return &firingFixture{managedFixture: f, hosts: approvalHosts(t, f, hosts)}
}

func (f *firingFixture) create(t *testing.T, principal domain.Principal, name string, spec resource.ScheduleSpec) *resource.Schedule {
	t.Helper()
	schedule, err := f.service.CreateSchedule(context.Background(), principal, name, spec, "")
	if err != nil {
		t.Fatal(err)
	}
	return schedule
}

// fire handles the schedule late after its next firing.
func (f *firingFixture) fire(t *testing.T, id resource.ID, late time.Duration) *resource.ScheduleFiring {
	t.Helper()
	schedule := f.read(t, id)
	if schedule.Status.NextFireAt == nil {
		t.Fatalf("schedule %s has no next firing", schedule.Name)
	}
	firing, err := f.service.FireSchedule(context.Background(), f.owner.WorkspaceID, id, schedule.Status.NextFireAt.Add(late))
	if err != nil {
		t.Fatal(err)
	}
	return firing
}

func (f *firingFixture) read(t *testing.T, id resource.ID) *resource.Schedule {
	t.Helper()
	schedule, err := f.service.GetSchedule(context.Background(), f.owner, string(id))
	if err != nil {
		t.Fatal(err)
	}
	return schedule
}

func (f *firingFixture) operationCount(t *testing.T) int {
	t.Helper()
	page, err := f.service.ListOperations(context.Background(), f.owner, resource.OperationListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return len(page.Items)
}

func TestFireScheduleCreatesOneOperation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFiringFixture(t, 2)
	schedule := f.create(t, f.operator, "nightly", scheduleSpec([]string{"echo", "secret-argument"}, f.hosts...))
	due := *schedule.Status.NextFireAt

	if firing, err := f.service.FireSchedule(ctx, f.owner.WorkspaceID, schedule.ID, due.Add(-time.Second)); firing != nil || err != nil {
		t.Fatalf("before the time = %+v, %v", firing, err)
	}
	firing := f.fire(t, schedule.ID, time.Minute)
	if firing == nil || firing.Outcome != resource.FiringFired || !firing.ScheduledFor.Equal(due) {
		t.Fatalf("firing = %+v", firing)
	}
	operation, err := f.service.GetOperation(ctx, f.owner, firing.OperationID)
	if err != nil || operation.CreatedBy.UserID != f.operator.UserID || operation.ScheduleID != schedule.ID ||
		operation.ScheduledFor == nil || !operation.ScheduledFor.Equal(due) || operation.Status.State != resource.OperationQueued ||
		len(operation.Spec.Targets) != 2 {
		t.Fatalf("operation = %+v, %v", operation, err)
	}
	after := f.read(t, schedule.ID)
	if after.Revision != 1 || !after.Status.NextFireAt.After(due) || after.Status.LastFiring == nil ||
		after.Status.LastFiring.OperationID != operation.ID {
		t.Fatalf("schedule = %+v", after.Status)
	}
	// A second replica at the same time finds nothing due.
	if again, err := f.service.FireSchedule(ctx, f.owner.WorkspaceID, schedule.ID, due.Add(time.Minute)); again != nil || err != nil {
		t.Fatalf("again = %+v, %v", again, err)
	}
	events := auditActions(t, f.managedFixture, domain.AuditOperationCreated)
	if len(events) != 1 || events[0].ActorUserID != f.operator.UserID || events[0].Source != "scheduler" ||
		events[0].Details["schedule_id"] != string(schedule.ID) {
		t.Fatalf("audit = %+v", events)
	}

	// The previous Operation has not finished: skipped.
	skipped := f.fire(t, schedule.ID, 0)
	if skipped.Outcome != resource.FiringSkipped || skipped.Reason != "previous_unfinished" || f.operationCount(t) != 1 {
		t.Fatalf("overlap = %+v", skipped)
	}
	// Past the starting deadline: missed, never run.
	missed := f.fire(t, schedule.ID, time.Hour)
	if missed.Outcome != resource.FiringMissed || f.operationCount(t) != 1 {
		t.Fatalf("late = %+v", missed)
	}
	if len(auditActions(t, f.managedFixture, domain.AuditScheduleSkipped)) != 1 || len(auditActions(t, f.managedFixture, domain.AuditScheduleMissed)) != 1 {
		t.Fatal("skipped and missed times need an audit event each")
	}
}

func TestFireScheduleSuspendsWhenAccessIsLost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		token  bool
		revoke func(t *testing.T, f *firingFixture, token int)
		now    time.Duration
		reason string
	}{
		"member removed": {reason: "member_removed", revoke: func(t *testing.T, f *firingFixture, _ int) {
			if err := f.stores.Users.RemoveWorkspaceMember(ctx, f.owner.WorkspaceID, f.operator.UserID); err != nil {
				t.Fatal(err)
			}
		}},
		"demoted": {reason: "permission_lost", revoke: func(t *testing.T, f *firingFixture, _ int) {
			if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, f.owner.WorkspaceID, f.operator.UserID, domain.RoleReader, 0); err != nil {
				t.Fatal(err)
			}
		}},
		"token revoked": {token: true, reason: "token_revoked", revoke: func(t *testing.T, f *firingFixture, token int) {
			if err := f.stores.Access.RevokeAPIToken(ctx, token, f.operator.UserID, f.owner.WorkspaceID); err != nil {
				t.Fatal(err)
			}
		}},
		"token expired": {token: true, reason: "token_expired", now: 100 * 24 * time.Hour},
		"token deleted": {reason: "token_deleted", revoke: func(*testing.T, *firingFixture, int) {}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFiringFixture(t, 1)
			principal := f.operator
			if tc.token {
				expires := time.Now().Add(48 * time.Hour)
				token := &domain.APIToken{UserID: principal.UserID, WorkspaceID: principal.WorkspaceID, Name: "ci",
					Role: domain.RoleOperator, TokenHash: string(make([]byte, 64)), CreatedAt: time.Now(), ExpiresAt: &expires}
				if err := f.stores.Access.CreateAPIToken(ctx, token); err != nil {
					t.Fatal(err)
				}
				principal.APITokenID = token.ID
			} else if tc.reason == "token_deleted" {
				principal.APITokenID = 999
			}
			schedule := f.create(t, principal, "nightly", scheduleSpec([]string{"uptime"}, f.hosts...))
			if tc.revoke != nil {
				tc.revoke(t, f, principal.APITokenID)
			}
			// A long deadline keeps the expired case inside it.
			now := schedule.Status.NextFireAt.Add(time.Minute)
			if tc.now != 0 {
				spec := schedule.Spec
				spec.Timetable.Cron = "*/5 * * * *"
				changed, err := f.service.UpdateSchedule(ctx, principal, schedule.ID, 1, spec, "")
				if err != nil {
					t.Fatal(err)
				}
				schedule, now = changed, time.Now().Add(tc.now).Truncate(5*time.Minute).Add(time.Minute)
			}
			firing, err := f.service.FireSchedule(ctx, f.owner.WorkspaceID, schedule.ID, now)
			if err != nil || firing == nil || firing.Outcome != resource.FiringSuspended || firing.Reason != tc.reason {
				t.Fatalf("firing = %+v, %v", firing, err)
			}
			after := f.read(t, schedule.ID)
			if after.Enabled || after.Status.NextFireAt != nil || after.Status.SuspendedReason != tc.reason || after.Revision != schedule.Revision+1 {
				t.Fatalf("schedule = %+v", after)
			}
			if f.operationCount(t) != 0 || len(auditActions(t, f.managedFixture, domain.AuditScheduleSuspended)) != 1 {
				t.Fatal("a suspension creates nothing and is audited")
			}
			// It stays suspended, even once the access is back.
			if tc.reason == "permission_lost" {
				if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, f.owner.WorkspaceID, f.operator.UserID, domain.RoleOperator, 0); err != nil {
					t.Fatal(err)
				}
			}
			if again, err := f.service.FireSchedule(ctx, f.owner.WorkspaceID, schedule.ID, now.Add(48*time.Hour)); again != nil || err != nil {
				t.Fatalf("after suspension = %+v, %v", again, err)
			}
		})
	}
}

func TestFireScheduleRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFiringFixture(t, 2)
	rule := scheduleSpec([]string{"uptime"})
	rule.Targets, rule.MaxTargets = &domain.TargetRule{All: true}, 2
	byRule := f.create(t, f.operator, "rule", rule)
	byID := f.create(t, f.operator, "ids", scheduleSpec([]string{"uptime"}, f.hosts[0]))
	refused := func(id resource.ID, reason string) {
		t.Helper()
		before := f.read(t, id)
		firing := f.fire(t, id, 0)
		if firing.Outcome != resource.FiringRefused || firing.Reason != reason {
			t.Fatalf("firing = %+v, want %s", firing, reason)
		}
		if after := f.read(t, id); !after.Enabled || !after.Status.NextFireAt.After(*before.Status.NextFireAt) {
			t.Fatalf("%s: the timetable must move on: %+v", reason, after.Status)
		}
	}

	allowed := f.execution.Load()
	f.execution.Store(&domain.ExecutionPolicy{})
	refused(byID.ID, "execution_not_allowed")
	f.execution.Store(allowed)

	// A third Host makes the rule match more than maxTargets.
	extra, err := f.service.GetHost(ctx, f.owner, f.hosts[0])
	if err != nil {
		t.Fatal(err)
	}
	third, err := f.service.CreateHost(ctx, f.owner, "web-extra", nil, extra.Spec)
	if err != nil {
		t.Fatal(err)
	}
	refused(byRule.ID, "too_many_targets")

	// A Host moved into a protected environment that was never confirmed.
	production := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "production", Protected: true}
	if err := f.stores.Environments.CreateEnvironment(ctx, production); err != nil {
		t.Fatal(err)
	}
	if err := f.service.UpdateHostInEnvironment(domain.WithConfirmedEnvironments(ctx, []string{"production"}), f.owner,
		f.hosts[0], extra.Metadata.Revision, extra.Metadata.Generation, production.ID, extra.Spec); err != nil {
		t.Fatal(err)
	}
	refused(byID.ID, "protected_environment")

	for _, id := range []resource.ID{f.hosts[0], f.hosts[1], third.Metadata.ID} {
		host, err := f.service.GetHost(ctx, f.owner, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.service.DeleteHost(domain.WithConfirmedEnvironments(ctx, []string{"production"}), f.owner, id, host.Metadata.Revision); err != nil {
			t.Fatal(err)
		}
	}
	// A deleted Host may stay listed until it is finalized.
	if firing := f.fire(t, byID.ID, 0); firing.Outcome != resource.FiringRefused {
		t.Fatalf("deleted host = %+v", firing)
	}
	if f.operationCount(t) != 0 || len(auditActions(t, f.managedFixture, domain.AuditScheduleRefused)) != 4 {
		t.Fatal("refused firings create nothing and are audited")
	}
}

func TestFireScheduleHeldForApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFiringFixture(t, 2)
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
	schedule := f.create(t, f.owner, "nightly", scheduleSpec([]string{"uptime"}, f.hosts...))
	firing := f.fire(t, schedule.ID, 0)
	operation, err := f.service.GetOperation(ctx, f.owner, firing.OperationID)
	if err != nil || operation.Status.State != resource.OperationPendingApproval || queuedIDs(t, f.managedFixture)[operation.ID] {
		t.Fatalf("operation = %+v, %v", operation, err)
	}
	if _, err := f.service.ApproveOperation(ctx, f.owner, operation.ID); !errors.Is(err, resource.ErrSelfApproval) {
		t.Fatalf("self-approval = %v", err)
	}
	if skipped := f.fire(t, schedule.ID, 0); skipped.Outcome != resource.FiringSkipped {
		t.Fatalf("while waiting for approval = %+v", skipped)
	}
}

// failingIdentities fails, then lets act run once, as a concurrent writer.
type failingIdentities struct {
	ScheduleIdentities
	err error
	act func()
}

func (i *failingIdentities) GetWorkspaceRole(ctx context.Context, userID int, workspaceID domain.WorkspaceID) (domain.Role, error) {
	if i.err != nil {
		return "", i.err
	}
	if i.act != nil {
		i.act()
		i.act = nil
	}
	return i.ScheduleIdentities.GetWorkspaceRole(ctx, userID, workspaceID)
}

func TestFireScheduleRetriesAndYields(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFiringFixture(t, 1)
	identities := &failingIdentities{ScheduleIdentities: f.stores.Access, err: errors.New("storage is down")}
	setDependency(t, f.service, "identities", identities)
	schedule := f.create(t, f.operator, "nightly", scheduleSpec([]string{"uptime"}, f.hosts...))
	now := *schedule.Status.NextFireAt
	if _, err := f.service.FireSchedule(ctx, f.owner.WorkspaceID, schedule.ID, now); err == nil {
		t.Fatal("a storage failure was not reported")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	identities.err = nil
	if _, err := f.service.FireSchedule(cancelled, f.owner.WorkspaceID, schedule.ID, now); err == nil {
		t.Fatal("a cancelled firing succeeded")
	}
	if after := f.read(t, schedule.ID); !after.Status.NextFireAt.Equal(now) || after.Status.LastFiring != nil || f.operationCount(t) != 0 {
		t.Fatalf("a failed firing wrote something: %+v", after.Status)
	}

	// A disable that lands during the firing wins.
	identities.act = func() {
		if _, err := f.service.DisableSchedule(ctx, f.owner, schedule.ID, 1); err != nil {
			t.Fatal(err)
		}
	}
	if firing, err := f.service.FireSchedule(ctx, f.owner.WorkspaceID, schedule.ID, now); firing != nil || err != nil {
		t.Fatalf("against a disable = %+v, %v", firing, err)
	}
	if f.operationCount(t) != 0 {
		t.Fatal("a disabled schedule created an Operation")
	}
}
