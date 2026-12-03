package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func newSchedule(t *testing.T, workspaceID int, name, argument string) *resource.Schedule {
	t.Helper()
	schedule, err := resource.NewSchedule(workspaceID, name, resource.ScheduleSpec{
		Timetable: resource.ScheduleTimetable{Cron: "0 3 * * *"}, Run: &resource.RunSpec{Argv: []string{"echo", argument}},
		Targets: &domain.TargetRule{Selector: "tier=web"}, MaxTargets: 3,
	}, resource.ActorRef{UserID: 7, APITokenID: 9}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return schedule
}

func testSchedules(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.Operations.(resource.ScheduleRepository)
	workspace, other := f.newWorkspace(t, "schedules"), f.newWorkspace(t, "other-schedules")

	schedule := newSchedule(t, workspace, "nightly", "secret-argument")
	next := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	schedule.Status.NextFireAt = &next
	if err := repository.CreateSchedule(ctx, schedule); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateSchedule(ctx, newSchedule(t, workspace, "nightly", "x")); !errors.Is(err, resource.ErrAlreadyExists) {
		t.Fatalf("duplicate name = %v", err)
	}
	if err := repository.CreateSchedule(ctx, newSchedule(t, other, "nightly", "x")); err != nil {
		t.Fatalf("the same name in another workspace = %v", err)
	}
	for _, ref := range []string{"nightly", string(schedule.ID)} {
		got, err := repository.GetSchedule(ctx, workspace, ref)
		if err != nil || got.ID != schedule.ID || !got.Enabled || got.RunsAs != schedule.RunsAs || got.Spec.Run.Argv[1] != "secret-argument" ||
			got.Spec.MaxTargets != 3 || got.Status.NextFireAt == nil || !got.Status.NextFireAt.Equal(next) {
			t.Fatalf("get %q = %+v, %v", ref, got, err)
		}
	}
	if _, err := repository.GetSchedule(ctx, other, string(schedule.ID)); !errors.Is(err, resource.ErrScheduleNotFound) {
		t.Fatalf("another workspace's schedule = %v", err)
	}
	if page, err := repository.ListSchedules(ctx, workspace, "", 10); err != nil || len(page) != 1 {
		t.Fatalf("list = %+v, %v", page, err)
	}

	change := *schedule
	change.Enabled, change.Status.NextFireAt, change.Revision = false, nil, 2
	if err := repository.UpdateSchedule(ctx, &change, 1, resource.ScheduleDisabled); err != nil {
		t.Fatal(err)
	}
	if err := repository.UpdateSchedule(ctx, &change, 1, resource.ScheduleDisabled); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale update = %v", err)
	}
	stranger := change
	stranger.WorkspaceID, stranger.Revision = other, 3
	if err := repository.UpdateSchedule(ctx, &stranger, 2, resource.ScheduleChanged); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("update through another workspace = %v", err)
	}
	if got, err := repository.GetSchedule(ctx, workspace, "nightly"); err != nil || got.Enabled || got.Status.NextFireAt != nil || got.Revision != 2 {
		t.Fatalf("after disable = %+v, %v", got, err)
	}

	if err := repository.DeleteSchedule(ctx, other, schedule.ID, 2); !errors.Is(err, resource.ErrScheduleNotFound) {
		t.Fatalf("delete through another workspace = %v", err)
	}
	if err := repository.DeleteSchedule(ctx, workspace, schedule.ID, 1); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale delete = %v", err)
	}
	if err := repository.DeleteSchedule(ctx, workspace, schedule.ID, 2); err != nil {
		t.Fatal(err)
	}
	if err := repository.DeleteSchedule(ctx, workspace, schedule.ID, 2); !errors.Is(err, resource.ErrScheduleNotFound) {
		t.Fatalf("delete again = %v", err)
	}

	events, err := f.stores.Audit.ListAuditEvents(ctx, workspace, domain.AuditFilter{Limit: domain.MaxAuditPageSize})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, event := range events {
		if event.TargetType != domain.AuditTargetSchedule {
			continue
		}
		actions[event.Action] = true
		if strings.Contains(fmt.Sprint(event.Details), "secret-argument") || event.Details["name"] != "nightly" {
			t.Errorf("audit details = %v", event.Details)
		}
	}
	for _, action := range []string{domain.AuditScheduleCreated, domain.AuditScheduleDisabled, domain.AuditScheduleDeleted} {
		if !actions[action] {
			t.Errorf("no %s audit event", action)
		}
	}
}

func testScheduleLimitRace(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.Operations.(resource.ScheduleRepository)
	workspace := f.newWorkspace(t, "schedule-limit")
	for i := range resource.MaxSchedules - 1 {
		if err := repository.CreateSchedule(ctx, newSchedule(t, workspace, fmt.Sprintf("s%d", i), "x")); err != nil {
			t.Fatal(err)
		}
	}
	schedules := []*resource.Schedule{newSchedule(t, workspace, "a", "x"), newSchedule(t, workspace, "b", "x"), newSchedule(t, workspace, "c", "x")}
	results := make([]error, len(schedules))
	var wait sync.WaitGroup
	for i, schedule := range schedules {
		wait.Go(func() { results[i] = repository.CreateSchedule(ctx, schedule) })
	}
	wait.Wait()
	created := 0
	for _, err := range results {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, domain.ErrInvalidInput):
			t.Errorf("create at the limit = %v", err)
		}
	}
	if created != 1 {
		t.Fatalf("%d concurrent creations passed the limit, want 1", created)
	}
}
