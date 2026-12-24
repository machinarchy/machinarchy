package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func scheduleSpec(argv []string, hosts ...resource.ID) resource.ScheduleSpec {
	return resource.ScheduleSpec{Timetable: resource.ScheduleTimetable{Cron: "0 3 * * *"},
		Task: resource.ExecTask(argv, false, 30), Concurrency: 1, HostIDs: hosts}
}

func TestSchedulePermissionsAndPrincipal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	ids := approvalHosts(t, f, 1)
	spec := scheduleSpec([]string{"echo", "secret-argument"}, ids...)

	if _, err := s.CreateSchedule(ctx, f.reader, "nightly", spec, ""); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("reader create = %v", err)
	}
	token := f.operator
	token.APITokenID = 12
	created, err := s.CreateSchedule(ctx, token, "nightly", spec, "")
	if err != nil {
		t.Fatal(err)
	}
	if !created.Enabled || created.RunsAs != (resource.ActorRef{UserID: f.operator.UserID, APITokenID: 12}) ||
		created.Status.NextFireAt == nil || !created.Status.NextFireAt.After(time.Now()) || created.Status.NextFireAt.Hour() != 3 {
		t.Fatalf("created = %+v", created)
	}
	// Nothing runs from creating a schedule.
	if operations, err := s.ListOperations(ctx, f.owner, resource.OperationListFilter{}); err != nil || len(operations.Items) != 0 {
		t.Fatalf("operations = %+v, %v", operations, err)
	}

	for name, err := range map[string]error{
		"update":  second(s.UpdateSchedule(ctx, f.reader, created.ID, 1, spec, "")),
		"enable":  second(s.EnableSchedule(ctx, f.reader, created.ID, 1, nil)),
		"disable": second(s.DisableSchedule(ctx, f.reader, created.ID, 1)),
		"delete":  s.DeleteSchedule(ctx, f.reader, created.ID, 1),
	} {
		if !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("reader %s = %v", name, err)
		}
	}

	read, err := s.GetSchedule(ctx, f.reader, "nightly")
	if err != nil || read.Spec.Task.Argv() != nil {
		t.Fatalf("reader get = %+v, %v; arguments must be hidden", read, err)
	}
	page, err := s.ListSchedules(ctx, f.reader, "", 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].Spec.Task.Argv() != nil {
		t.Fatalf("reader list = %+v, %v", page, err)
	}
	if full, err := s.GetSchedule(ctx, f.operator, "nightly"); err != nil || len(full.Spec.Task.Argv()) != 2 {
		t.Fatalf("operator get = %+v, %v", full, err)
	}

	elsewhere := f.owner
	elsewhere.WorkspaceID++
	if _, err := s.GetSchedule(ctx, elsewhere, string(created.ID)); !errors.Is(err, resource.ErrScheduleNotFound) {
		t.Fatalf("other workspace get = %v", err)
	}
	if _, err := s.DisableSchedule(ctx, elsewhere, created.ID, 1); !errors.Is(err, resource.ErrScheduleNotFound) {
		t.Fatalf("other workspace disable = %v", err)
	}
	if err := s.DeleteSchedule(ctx, elsewhere, created.ID, 1); !errors.Is(err, resource.ErrScheduleNotFound) {
		t.Fatalf("other workspace delete = %v", err)
	}

	// A change rebinds; a disable does not, and a change leaves it disabled.
	changed, err := s.UpdateSchedule(ctx, f.owner, created.ID, 1, spec, "")
	if err != nil || changed.RunsAs.UserID != f.owner.UserID || changed.RunsAs.APITokenID != 0 ||
		!changed.Status.NextFireAt.Equal(*created.Status.NextFireAt) {
		t.Fatalf("update = %+v, %v", changed, err)
	}
	if _, err := s.UpdateSchedule(ctx, f.owner, created.ID, 1, spec, ""); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale update = %v", err)
	}
	disabled, err := s.DisableSchedule(ctx, f.operator, created.ID, 2)
	if err != nil || disabled.Enabled || disabled.Status.NextFireAt != nil || disabled.RunsAs.UserID != f.owner.UserID {
		t.Fatalf("disable = %+v, %v", disabled, err)
	}
	changed, err = s.UpdateSchedule(ctx, f.operator, created.ID, 3, spec, "")
	if err != nil || changed.Enabled || changed.Status.NextFireAt != nil {
		t.Fatalf("update of a disabled schedule = %+v, %v", changed, err)
	}
	enabled, err := s.EnableSchedule(ctx, f.owner, created.ID, 4, nil)
	if err != nil || !enabled.Enabled || enabled.Status.NextFireAt == nil || enabled.RunsAs.UserID != f.owner.UserID {
		t.Fatalf("enable = %+v, %v", enabled, err)
	}

	// Disabling works even when the schedule could not be created any more.
	f.execution.Store(&domain.ExecutionPolicy{})
	if _, err := s.EnableSchedule(ctx, f.owner, created.ID, 5, nil); !errors.Is(err, domain.ErrExecutionNotAllowed) {
		t.Fatalf("enable with execution disabled = %v", err)
	}
	if _, err := s.DisableSchedule(ctx, f.owner, created.ID, 5); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSchedule(ctx, f.owner, created.ID, 6); err != nil {
		t.Fatal(err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestScheduleDefinitionIsChecked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	ids := approvalHosts(t, f, 3)
	rule := func(bound int) resource.ScheduleSpec {
		spec := scheduleSpec([]string{"uptime"})
		spec.Targets, spec.MaxTargets = &domain.TargetRule{All: true}, bound
		return spec
	}
	refused := func(name string, spec resource.ScheduleSpec, hash string, want error) {
		t.Helper()
		if _, err := s.CreateSchedule(ctx, f.owner, "x", spec, hash); !errors.Is(err, want) {
			t.Errorf("%s = %v, want %v", name, err, want)
		}
	}
	refused("more than maxTargets", rule(2), "", domain.ErrInvalidInput)
	refused("changed targets", rule(3), "not-the-hash", resource.ErrTargetsChanged)
	refused("hash with hostIds", scheduleSpec([]string{"uptime"}, ids...), "hash", domain.ErrInvalidInput)
	nothing := rule(3)
	nothing.Targets = &domain.TargetRule{Selector: "tier=none"}
	refused("no hosts match", nothing, "", domain.ErrInvalidInput)
	unknown, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	refused("unknown host", scheduleSpec([]string{"uptime"}, unknown), "", resource.ErrHostNotFound)
	slow := scheduleSpec([]string{"uptime"}, ids...)
	slow.Task.TimeoutSeconds = 0
	refused("run bounds", slow, "", resource.ErrInvalidResource)
	never := scheduleSpec([]string{"uptime"}, ids...)
	never.Timetable.Cron = "0 0 30 2 *"
	refused("never occurs", never, "", domain.ErrInvalidInput)
	capability := scheduleSpec(nil, ids...)
	capability.Task, capability.Concurrency = resource.TaskSpec{Name: "service.status"}, 0
	refused("capability on SSH hosts", capability, "", domain.ErrInvalidInput)

	f.execution.Store(&domain.ExecutionPolicy{})
	refused("execution disabled", scheduleSpec([]string{"uptime"}, ids...), "", domain.ErrExecutionNotAllowed)
	allowed, err := domain.NewExecutionPolicy(true, []string{"/usr/bin/uptime"})
	if err != nil {
		t.Fatal(err)
	}
	f.execution.Store(&allowed)
	refused("program not allowed", scheduleSpec([]string{"/bin/rm"}, ids...), "", domain.ErrExecutionNotAllowed)
}

func TestScheduleProtectedEnvironmentConfirmation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	ids := approvalHosts(t, f, 1)
	prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod"}
	if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
		t.Fatal(err)
	}
	host, err := s.GetHost(ctx, f.owner, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateHostInEnvironment(ctx, f.owner, ids[0], host.Metadata.Revision, host.Metadata.Generation, prod.ID, host.Spec); err != nil {
		t.Fatal(err)
	}
	created, err := s.CreateSchedule(ctx, f.owner, "before", scheduleSpec([]string{"uptime"}, ids...), "")
	if err != nil {
		t.Fatal(err)
	}
	protected := true
	if _, err := f.stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{ID: prod.ID, WorkspaceID: prod.WorkspaceID, Name: prod.Name, Protected: &protected}); err != nil {
		t.Fatal(err)
	}
	const name = "prod"

	// A confirmation of the request alone is not the standing one.
	confirmed := domain.WithConfirmedEnvironments(ctx, []string{name})
	spec := scheduleSpec([]string{"uptime"}, ids...)
	if _, err := s.CreateSchedule(confirmed, f.owner, "after", spec, ""); !errors.Is(err, domain.ErrProtectedEnvironmentConfirmation) {
		t.Fatalf("create without confirmation = %v", err)
	}
	if _, err := s.EnableSchedule(confirmed, f.owner, created.ID, 1, nil); !errors.Is(err, domain.ErrProtectedEnvironmentConfirmation) {
		t.Fatalf("enable without confirmation = %v", err)
	}
	if _, err := s.UpdateSchedule(ctx, f.owner, created.ID, 1, spec, ""); !errors.Is(err, domain.ErrProtectedEnvironmentConfirmation) {
		t.Fatalf("update without confirmation = %v", err)
	}
	if _, err := s.DisableSchedule(ctx, f.owner, created.ID, 1); err != nil {
		t.Fatalf("disable needs no confirmation: %v", err)
	}
	spec.ConfirmEnvironment = []string{name}
	if _, err := s.CreateSchedule(ctx, f.owner, "after", spec, ""); err != nil {
		t.Fatal(err)
	}
	enabled, err := s.EnableSchedule(ctx, f.owner, created.ID, 2, []string{name})
	if err != nil || len(enabled.Spec.ConfirmEnvironment) != 1 {
		t.Fatalf("enable = %+v, %v", enabled, err)
	}
}

// A capability without input must still be valid after it was stored.
func TestScheduleCapabilityRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	ids := approvalHosts(t, f, 1)
	spec := scheduleSpec(nil, ids...)
	spec.Task, spec.Concurrency = resource.TaskSpec{Name: "system.facts"}, 0
	created, err := s.CreateSchedule(ctx, f.owner, "facts", spec, "")
	if err != nil || created.Spec.Task.TimeoutSeconds != resource.DefaultTaskTimeoutSeconds {
		t.Fatalf("create = %+v, %v", created, err)
	}
	if _, err := s.DisableSchedule(ctx, f.owner, created.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnableSchedule(ctx, f.owner, created.ID, 2, nil); err != nil {
		t.Fatalf("enable of the stored capability = %v", err)
	}
}
