package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func testConfigEnforcements(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	history := f.stores.ResourceHosts.(resource.ConfigReconciliationRepository)
	enforcements := f.stores.ResourceHosts.(resource.ConfigEnforcementRepository)
	other := f.newWorkspace(t, "other-enforcements")
	web := createConfiguration(t, repository, 1, "web-enforced")
	build := func(name, mode string) *resource.ConfigAssignment {
		t.Helper()
		assignment, err := resource.NewConfigAssignment(1, name, resource.ConfigAssignmentSpec{ConfigurationID: web.ID, Revision: 1, Mode: mode,
			Targets: domain.TargetRule{All: true}, MaxTargets: 5}, 1, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
			t.Fatal(err)
		}
		return assignment
	}
	enforced, detected := build("enforced", resource.ModeEnforce), build("detected", resource.ModeDetect)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	record := func(assignment *resource.ConfigAssignment, at time.Time) *resource.ConfigReconciliation {
		t.Helper()
		entry, err := resource.NewConfigReconciliation(assignment, &resource.ConfigPlan{ID: mustID(t), WorkspaceID: 1}, "", at)
		if err != nil {
			t.Fatal(err)
		}
		if err := history.RecordConfigReconciliation(ctx, entry); err != nil {
			t.Fatal(err)
		}
		return entry
	}
	fresh, old, notEnforced := record(enforced, now), record(enforced, now.Add(-time.Hour)), record(detected, now)
	_ = notEnforced

	// Detect assignments and old checks are not listed; an enforce assignment is also due for a check.
	listed, err := enforcements.ListConfigChecksToEnforce(ctx, 1, now.Add(-time.Minute), "", 10)
	if err != nil || len(listed) != 1 || listed[0].ID != fresh.ID || listed[0].PlanID != fresh.PlanID {
		t.Fatalf("checks to enforce = %+v, %v", listed, err)
	}
	if listed, err := enforcements.ListConfigChecksToEnforce(ctx, other, now.Add(-time.Hour), "", 10); err != nil || len(listed) != 0 {
		t.Fatalf("another workspace's checks = %+v, %v", listed, err)
	}
	if listed, err := enforcements.ListConfigChecksToEnforce(ctx, 1, now.Add(-2*time.Hour), fresh.ID, 10); err != nil || len(listed) != 0 && listed[0].ID <= fresh.ID {
		t.Fatalf("checks after %s = %+v, %v", fresh.ID, listed, err)
	}
	due, err := history.ListConfigAssignmentsDueForCheck(ctx, 1, now.Add(time.Hour), "", 10)
	if err != nil || len(due) != 2 {
		t.Fatalf("due assignments = %+v, %v", due, err)
	}

	handled := &resource.ConfigEnforcement{ReconciliationID: fresh.ID, WorkspaceID: 1, AssignmentID: enforced.ID, HandledAt: now, Outcome: resource.EnforceApplying}
	attempts := []resource.ConfigEnforcementAttempt{
		{AssignmentID: enforced.ID, AssignmentVersion: 1, HostID: "host-a", ItemID: "motd", Attempts: 1, LastAttemptAt: now},
		{AssignmentID: enforced.ID, AssignmentVersion: 1, HostID: "host-b", ItemID: "motd", Attempts: 2, LastAttemptAt: now},
	}
	if err := enforcements.RecordConfigEnforcement(ctx, handled, attempts, nil); err != nil {
		t.Fatal(err)
	}
	if listed, err := enforcements.ListConfigChecksToEnforce(ctx, 1, now.Add(-time.Minute), "", 10); err != nil || len(listed) != 0 {
		t.Fatalf("a handled check is listed again: %+v, %v", listed, err)
	}
	// A check handled twice is a conflict and changes nothing.
	again := *handled
	again.Outcome = resource.EnforceHeld
	if err := enforcements.RecordConfigEnforcement(ctx, &again, []resource.ConfigEnforcementAttempt{{AssignmentID: enforced.ID, AssignmentVersion: 1,
		HostID: "host-a", ItemID: "motd", Attempts: 9, LastAttemptAt: now}}, nil); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("second record = %v", err)
	}
	stored, err := enforcements.ListConfigEnforcementAttempts(ctx, 1, enforced.ID)
	if err != nil || len(stored) != 2 {
		t.Fatalf("attempts = %+v, %v", stored, err)
	}
	for _, row := range stored {
		if row.HostID == "host-a" && (row.Attempts != 1 || !row.LastAttemptAt.Equal(now) || row.AssignmentVersion != 1) {
			t.Fatalf("attempt changed by a refused record: %+v", row)
		}
	}
	if stored, err := enforcements.ListConfigEnforcementAttempts(ctx, other, enforced.ID); err != nil || len(stored) != 0 {
		t.Fatalf("another workspace's attempts = %+v, %v", stored, err)
	}

	// Attempts are updated in place and cleared by key.
	next := &resource.ConfigEnforcement{ReconciliationID: old.ID, WorkspaceID: 1, AssignmentID: enforced.ID, HandledAt: now.Add(time.Hour), Outcome: resource.EnforceClean}
	bumped := resource.ConfigEnforcementAttempt{AssignmentID: enforced.ID, AssignmentVersion: 2, HostID: "host-a", ItemID: "motd", Attempts: 1, LastAttemptAt: now.Add(time.Hour)}
	if err := enforcements.RecordConfigEnforcement(ctx, next, []resource.ConfigEnforcementAttempt{bumped},
		[]resource.ConfigEnforcementKey{{HostID: "host-b", ItemID: "motd"}}); err != nil {
		t.Fatal(err)
	}
	stored, err = enforcements.ListConfigEnforcementAttempts(ctx, 1, enforced.ID)
	if err != nil || len(stored) != 1 || stored[0].HostID != "host-a" || stored[0].AssignmentVersion != 2 || stored[0].Attempts != 1 {
		t.Fatalf("attempts after the update = %+v, %v", stored, err)
	}
	if err := enforcements.RecordConfigEnforcement(ctx, &resource.ConfigEnforcement{ReconciliationID: notEnforced.ID, WorkspaceID: 1, AssignmentID: detected.ID,
		HandledAt: now, Outcome: "unknown"}, nil, nil); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("an unknown outcome = %v", err)
	}

	// What an assignment held goes with it.
	if err := repository.DeleteConfigAssignment(ctx, 1, enforced.ID, enforced.ResourceVersion); err != nil {
		t.Fatal(err)
	}
	if stored, err := enforcements.ListConfigEnforcementAttempts(ctx, 1, enforced.ID); err != nil || len(stored) != 0 {
		t.Fatalf("attempts of a deleted assignment = %+v, %v", stored, err)
	}
	if n := countRows(t, f, `SELECT COUNT(*) FROM config_enforcements`); n != 0 {
		t.Fatalf("%d enforcement records outlived their assignment", n)
	}
}

func testConfigStandingApprovals(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	approvals := f.stores.ResourceHosts.(resource.ConfigStandingApprovalRepository)
	other := f.newWorkspace(t, "other-approvals")
	web := createConfiguration(t, repository, 1, "web-approved")
	assignment, err := resource.NewConfigAssignment(1, "approved", resource.ConfigAssignmentSpec{ConfigurationID: web.ID, Revision: 1, Mode: resource.ModeEnforce,
		Targets: domain.TargetRule{All: true}, MaxTargets: 5}, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	approval := &resource.ConfigStandingApproval{AssignmentID: assignment.ID, WorkspaceID: 1, AssignmentVersion: assignment.ResourceVersion,
		DocumentSHA256: "abc", MaxTargets: 5, ProtectedHosts: []resource.ID{mustID(t)}, ApprovedBy: 2, ApprovedAt: now}

	if _, err := approvals.GetConfigStandingApproval(ctx, 1, assignment.ID); !errors.Is(err, resource.ErrConfigStandingApprovalNotFound) {
		t.Fatalf("approval before saving = %v", err)
	}
	if err := approvals.SaveConfigStandingApproval(ctx, approval); err != nil {
		t.Fatal(err)
	}
	got, err := approvals.GetConfigStandingApproval(ctx, 1, assignment.ID)
	if err != nil || got.DocumentSHA256 != "abc" || got.MaxTargets != 5 || got.ApprovedBy != 2 || !got.ApprovedAt.Equal(now) ||
		len(got.ProtectedHosts) != 1 || got.ProtectedHosts[0] != approval.ProtectedHosts[0] || !got.Covers(assignment, "abc") || got.Covers(assignment, "other") {
		t.Fatalf("stored approval = %+v, %v", got, err)
	}
	if _, err := approvals.GetConfigStandingApproval(ctx, other, assignment.ID); !errors.Is(err, resource.ErrConfigStandingApprovalNotFound) {
		t.Fatalf("another workspace's approval = %v", err)
	}
	events, err := f.stores.Audit.ListAuditEvents(ctx, 1, domain.AuditFilter{Action: domain.AuditConfigAssignmentEnforcementApproved})
	if err != nil || len(events) != 1 || events[0].TargetID != string(assignment.ID) {
		t.Fatalf("approval audit events = %+v, %v", events, err)
	}

	// The confirmation of the only owner replaces it, and is no approval in the history.
	approval.ConfirmedNote, approval.ApprovedBy = "the only owner", f.onlyOwner(t, 1)
	f.onlyOwnerIsCounted(t, 1, approval.ApprovedBy, now, func() error { return approvals.SaveConfigStandingApproval(ctx, approval) })
	if err := approvals.SaveConfigStandingApproval(ctx, approval); err != nil {
		t.Fatal(err)
	}
	if got, err = approvals.GetConfigStandingApproval(ctx, 1, assignment.ID); err != nil || got.ConfirmedNote != "the only owner" {
		t.Fatalf("confirmed approval = %+v, %v", got, err)
	}
	for action, want := range map[string]int{domain.AuditConfigAssignmentEnforcementApproved: 1, domain.AuditConfigAssignmentEnforcementConfirmed: 1} {
		if events, err = f.stores.Audit.ListAuditEvents(ctx, 1, domain.AuditFilter{Action: action}); err != nil || len(events) != want {
			t.Fatalf("%s events = %+v, %v", action, events, err)
		}
	}

	// A second approval replaces that one, note and all.
	approval.ApprovedBy, approval.ProtectedHosts, approval.ConfirmedNote = 3, nil, ""
	if err := approvals.SaveConfigStandingApproval(ctx, approval); err != nil {
		t.Fatal(err)
	}
	if got, err = approvals.GetConfigStandingApproval(ctx, 1, assignment.ID); err != nil || got.ApprovedBy != 3 || got.ConfirmedNote != "" || len(got.ProtectedHosts) != 0 {
		t.Fatalf("replaced approval = %+v, %v", got, err)
	}

	// An approval of an older version or other maxTargets is refused, and changes nothing.
	stale := *approval
	stale.AssignmentVersion, stale.ApprovedBy = assignment.ResourceVersion+1, 9
	if err := approvals.SaveConfigStandingApproval(ctx, &stale); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale approval = %v", err)
	}
	stale.AssignmentVersion, stale.MaxTargets = assignment.ResourceVersion, 6
	if err := approvals.SaveConfigStandingApproval(ctx, &stale); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("approval for another maxTargets = %v", err)
	}
	invalid := *approval
	invalid.DocumentSHA256 = ""
	if err := approvals.SaveConfigStandingApproval(ctx, &invalid); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("invalid approval = %v", err)
	}
	if got, err = approvals.GetConfigStandingApproval(ctx, 1, assignment.ID); err != nil || got.ApprovedBy != 3 {
		t.Fatalf("approval after refused saves = %+v, %v", got, err)
	}

	// It goes with its assignment.
	if err := repository.DeleteConfigAssignment(ctx, 1, assignment.ID, assignment.ResourceVersion); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, f, `SELECT COUNT(*) FROM config_standing_approvals`); n != 0 {
		t.Fatalf("%d approvals outlived their assignment", n)
	}
}
