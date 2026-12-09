package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func testConfigEnforcementPauses(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	pauses := f.stores.ResourceHosts.(resource.ConfigEnforcementPauseRepository)
	other := f.newWorkspace(t, "other-pauses")
	web := createConfiguration(t, repository, 1, "web-paused")
	assignment, err := resource.NewConfigAssignment(1, "paused", resource.ConfigAssignmentSpec{ConfigurationID: web.ID, Revision: 1, Mode: resource.ModeEnforce,
		Targets: domain.TargetRule{All: true}, MaxTargets: 5}, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	build := func(kind string, start, end time.Time, host resource.ID) *resource.ConfigEnforcementPause {
		t.Helper()
		pause, err := resource.NewConfigEnforcementPause(1, assignment.ID, kind, host, start, end, "because", 1, 0, now)
		if err != nil {
			t.Fatal(err)
		}
		return pause
	}
	window := build(resource.PauseWindow, now.Add(time.Hour), now.Add(2*time.Hour), "")
	suppression := build(resource.PauseSuppression, now, now.Add(30*time.Minute), mustID(t))
	for _, pause := range []*resource.ConfigEnforcementPause{window, suppression} {
		if err := pauses.CreateConfigEnforcementPause(ctx, pause); err != nil {
			t.Fatal(err)
		}
	}

	// Soonest ending first; ended ones and other workspaces' are not listed.
	listed, err := pauses.ListConfigEnforcementPauses(ctx, 1, assignment.ID, now)
	if err != nil || len(listed) != 2 || listed[0].ID != suppression.ID || listed[1].ID != window.ID ||
		listed[0].HostID != suppression.HostID || !listed[1].StartsAt.Equal(window.StartsAt) || listed[1].Reason != "because" {
		t.Fatalf("pauses = %+v, %v", listed, err)
	}
	if listed, err := pauses.ListConfigEnforcementPauses(ctx, 1, assignment.ID, now.Add(45*time.Minute)); err != nil || len(listed) != 1 || listed[0].ID != window.ID {
		t.Fatalf("pauses after 45 minutes = %+v, %v", listed, err)
	}
	if listed, err := pauses.ListConfigEnforcementPauses(ctx, other, assignment.ID, now); err != nil || len(listed) != 0 {
		t.Fatalf("another workspace's pauses = %+v, %v", listed, err)
	}
	foreign := build(resource.PauseSuppression, now, now.Add(time.Hour), "")
	foreign.WorkspaceID = other
	if err := pauses.CreateConfigEnforcementPause(ctx, foreign); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		t.Fatalf("pause in another workspace = %v", err)
	}
	invalid := *window
	invalid.Reason = ""
	if err := pauses.CreateConfigEnforcementPause(ctx, &invalid); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("invalid pause = %v", err)
	}

	// Ending one is audited; an unknown one is not found.
	if err := pauses.DeleteConfigEnforcementPause(ctx, 1, assignment.ID, suppression.ID); err != nil {
		t.Fatal(err)
	}
	if err := pauses.DeleteConfigEnforcementPause(ctx, 1, assignment.ID, suppression.ID); !errors.Is(err, resource.ErrConfigEnforcementPauseNotFound) {
		t.Fatalf("second delete = %v", err)
	}
	if err := pauses.DeleteConfigEnforcementPause(ctx, other, assignment.ID, window.ID); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		t.Fatalf("delete from another workspace = %v", err)
	}
	for action, want := range map[string]int{domain.AuditConfigAssignmentEnforcementPaused: 2, domain.AuditConfigAssignmentEnforcementResumed: 1} {
		events, err := f.stores.Audit.ListAuditEvents(ctx, 1, domain.AuditFilter{Action: action})
		if err != nil || len(events) != want || events[0].TargetID != string(assignment.ID) {
			t.Fatalf("%s audit events = %+v, %v", action, events, err)
		}
	}

	// Pauses that ended are dropped by the next create, and all go with the assignment.
	late := build(resource.PauseSuppression, now, now.Add(time.Hour), "")
	late.CreatedAt = now.Add(3 * time.Hour)
	late.StartsAt, late.EndsAt = late.CreatedAt, late.CreatedAt.Add(time.Hour)
	if err := pauses.CreateConfigEnforcementPause(ctx, late); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, f, `SELECT COUNT(*) FROM config_enforcement_pauses`); n != 1 {
		t.Fatalf("%d pauses stored after the ended one was dropped, want 1", n)
	}
	if err := repository.DeleteConfigAssignment(ctx, 1, assignment.ID, assignment.ResourceVersion); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, f, `SELECT COUNT(*) FROM config_enforcement_pauses`); n != 0 {
		t.Fatalf("%d pauses outlived their assignment", n)
	}
}
