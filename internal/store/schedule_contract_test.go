package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
)

func newSchedule(t *testing.T, workspaceID domain.WorkspaceID, name, argument string) *resource.Schedule {
	t.Helper()
	schedule, err := resource.NewSchedule(workspaceID, name, resource.ScheduleSpec{
		Timetable: resource.ScheduleTimetable{Cron: "0 3 * * *"}, Task: resource.ExecTask([]string{"echo", argument}, false, 0),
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
		if err != nil || got.ID != schedule.ID || !got.Enabled || got.RunsAs != schedule.RunsAs || got.Spec.Task.Argv()[1] != "secret-argument" ||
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

func testScheduleFiring(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.Operations.(resource.ScheduleRepository)
	firing := f.stores.Operations.(resource.ScheduleFiringRepository)
	workspace := f.newWorkspace(t, "schedule-firing")
	schedule := newSchedule(t, workspace, "nightly", "x")
	due := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	next := due.Add(24 * time.Hour)
	schedule.Status.NextFireAt = &due
	if err := repository.CreateSchedule(ctx, schedule); err != nil {
		t.Fatal(err)
	}
	key := resource.ScheduleKey{WorkspaceID: workspace, ID: schedule.ID}
	for after, want := range map[resource.ScheduleKey]bool{{}: true, {WorkspaceID: workspace}: true, key: false, {WorkspaceID: workspace + 1}: false} {
		keys, err := firing.ListScheduleKeys(ctx, after, 500)
		if err != nil || slices.Contains(keys, key) != want {
			t.Fatalf("keys after %+v = %v, %v", after, keys, err)
		}
	}
	// A write wakes the Scheduler; a disabled schedule is not listed.
	scheduleEvents := func() (n int) {
		t.Helper()
		db := f.raw(t)
		if err := db.QueryRowContext(ctx, f.pick(`SELECT COUNT(*) FROM outbox_events WHERE event_type=? AND subject_id=?`,
			`SELECT COUNT(*) FROM outbox_events WHERE event_type=$1 AND subject_id=$2`), eventing.ScheduleChanged, string(schedule.ID)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := scheduleEvents(); got != 1 {
		t.Fatalf("events after create = %d", got)
	}
	read, err := repository.GetSchedule(ctx, workspace, "nightly")
	if err != nil {
		t.Fatal(err)
	}
	commit := resource.FiringCommit{Next: &next, At: due, Missed: 2,
		Firing: resource.ScheduleFiring{ScheduledFor: due, Outcome: resource.FiringSkipped, Reason: "previous_unfinished"}}

	// Replicas that read the same schedule: one writes.
	results := make([]error, 4)
	var wait sync.WaitGroup
	for i := range results {
		wait.Go(func() { results[i] = firing.CommitFiring(ctx, read, commit) })
	}
	wait.Wait()
	written := 0
	for _, err := range results {
		switch {
		case err == nil:
			written++
		case !errors.Is(err, resource.ErrConflict):
			t.Errorf("concurrent commit = %v", err)
		}
	}
	if written != 1 {
		t.Fatalf("%d concurrent commits wrote, want 1", written)
	}
	after, err := repository.GetSchedule(ctx, workspace, "nightly")
	if err != nil || after.Revision != 1 || !after.Status.NextFireAt.Equal(next) || after.Status.LastFiring == nil ||
		after.Status.LastFiring.Outcome != resource.FiringSkipped {
		t.Fatalf("after = %+v, %v", after, err)
	}

	// A change that keeps the timetable, made from the earlier read, must not
	// bring back the time already handled.
	change := *read
	change.Revision = 2
	if err := repository.UpdateSchedule(ctx, &change, 1, resource.ScheduleRedefined); err != nil {
		t.Fatal(err)
	}
	if got := scheduleEvents(); got != 2 {
		t.Fatalf("events after update = %d", got)
	}
	current, err := repository.GetSchedule(ctx, workspace, "nightly")
	if err != nil || !current.Status.NextFireAt.Equal(next) || current.Status.LastFiring == nil {
		t.Fatalf("redefined = %+v, %v", current, err)
	}
	// The change wins over a firing read before it.
	later := next.Add(24 * time.Hour)
	commit.Next = &later
	if err := firing.CommitFiring(ctx, after, commit); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("commit over a change = %v", err)
	}

	suspend := resource.FiringCommit{At: next, Firing: resource.ScheduleFiring{ScheduledFor: next, Outcome: resource.FiringSuspended, Reason: "member_removed"}}
	if err := firing.CommitFiring(ctx, current, suspend); err != nil {
		t.Fatal(err)
	}
	stopped, err := repository.GetSchedule(ctx, workspace, "nightly")
	if err != nil || stopped.Enabled || stopped.Revision != 3 || stopped.Status.NextFireAt != nil || stopped.Status.SuspendedReason != "member_removed" {
		t.Fatalf("suspended = %+v, %v", stopped, err)
	}
	if busy, err := firing.ScheduleHasUnfinishedOperation(ctx, workspace, schedule.ID); busy || err != nil {
		t.Fatalf("unfinished = %v, %v", busy, err)
	}

	events, err := f.stores.Audit.ListAuditEvents(ctx, workspace, domain.AuditFilter{Limit: domain.MaxAuditPageSize})
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, event := range events {
		count[event.Action]++
	}
	if count[domain.AuditScheduleSkipped] != 1 || count[domain.AuditScheduleMissed] != 1 || count[domain.AuditScheduleSuspended] != 1 {
		t.Fatalf("audit = %v", count)
	}
}
