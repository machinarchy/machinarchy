package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestApprovalExpiryAndScheduleTimesFollowTheClock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 2)
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
	now := time.Date(2030, 5, 1, 12, 0, 0, 0, time.UTC)
	f.service.clock = func() time.Time { return now }

	schedule, err := f.service.CreateSchedule(ctx, f.operator, "nightly", scheduleSpec([]string{"uptime"}, hosts...), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2030, 5, 2, 3, 0, 0, 0, time.UTC); schedule.Status.NextFireAt == nil || !schedule.Status.NextFireAt.Equal(want) {
		t.Fatalf("next firing = %v, want %v", schedule.Status.NextFireAt, want)
	}

	held, err := f.service.SubmitOperation(ctx, f.operator, hosts, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	if held.Status.Approval == nil || !held.Status.Approval.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("approval = %+v, want expiry an hour after %v", held.Status.Approval, now)
	}
	now = now.Add(time.Hour + time.Nanosecond)
	if _, err := f.service.ApproveOperation(ctx, f.owner, held.ID); !errors.Is(err, resource.ErrApprovalExpired) {
		t.Fatalf("late approval = %v, want ErrApprovalExpired", err)
	}
}
