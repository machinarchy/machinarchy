package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// TestEnforceWaitsDuringMaintenanceWindow: inside a window drift is recorded
// but nothing is applied and no attempt counts; after it enforcement resumes.
func TestEnforceWaitsDuringMaintenanceWindow(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setDependency(t, f.service, "identities", f.stores.Access)
		approvalHosts(t, f, 2)
		assignment := enforcing(t, f, "motd")
		start := time.Now().UTC().Truncate(time.Second)
		window, err := f.service.PauseConfigEnforcement(ctx, f.operator, "enforced", resource.PauseWindow, "", start.Add(time.Hour), start.Add(2*time.Hour), "database maintenance")
		if err != nil || window.Kind != resource.PauseWindow {
			t.Fatalf("window = %+v, %v", window, err)
		}
		if status := enforceStatus(t, f, assignment); status.State != resource.EnforcementActive {
			t.Fatalf("status before the window = %+v", status)
		}

		got, _ := enforceRound(t, f, assignment, start.Add(90*time.Minute), drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceHeld || !strings.Contains(got.Message, "maintenance window") || !strings.Contains(got.Message, "database maintenance") {
			t.Fatalf("inside the window = %+v", got)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 0 {
			t.Fatalf("an apply was requested inside the window: %+v", events)
		}
		if counts := attemptsOf(t, f, assignment); len(counts) != 0 {
			t.Fatalf("a held check counted attempts: %v", counts)
		}

		// Drift is still reported while enforcement waits.
		view, err := f.service.GetConfigAssignmentDrift(ctx, f.operator, "enforced")
		if err != nil || view.State != DriftDrifted || len(view.Pauses) != 1 || view.Pauses[0].ID != window.ID {
			t.Fatalf("drift view = %+v, %v", view, err)
		}

		if got, _ := enforceRound(t, f, assignment, start.Add(3*time.Hour), drifted("motd")); got == nil || got.Outcome != resource.EnforceApplying {
			t.Fatalf("after the window = %+v", got)
		}
	})
}

// TestEnforceSuppression: a suppression of the whole assignment holds until it
// is ended early; one for a Host leaves the other Hosts enforced.
func TestEnforceSuppression(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setDependency(t, f.service, "identities", f.stores.Access)
		hosts := approvalHosts(t, f, 2)
		assignment := enforcing(t, f, "motd")
		now := time.Now().UTC().Truncate(time.Second)

		whole, err := f.service.PauseConfigEnforcement(ctx, f.operator, "enforced", resource.PauseSuppression, "", time.Time{}, now.Add(24*time.Hour), "investigating")
		if err != nil || !whole.StartsAt.Before(now.Add(time.Minute)) {
			t.Fatalf("suppression = %+v, %v", whole, err)
		}
		if status := enforceStatus(t, f, assignment); status.State != resource.EnforcementPaused || !strings.Contains(status.Message, "investigating") {
			t.Fatalf("status = %+v", status)
		}
		at := now.Add(time.Minute)
		if got, _ := enforceRound(t, f, assignment, at, drifted("motd")); got == nil || got.Outcome != resource.EnforceHeld {
			t.Fatalf("suppressed = %+v", got)
		}
		if err := f.service.ResumeConfigEnforcement(ctx, f.operator, "enforced", string(whole.ID)); err != nil {
			t.Fatal(err)
		}
		if err := f.service.ResumeConfigEnforcement(ctx, f.operator, "enforced", string(whole.ID)); !errors.Is(err, resource.ErrConfigEnforcementPauseNotFound) {
			t.Fatalf("second resume = %v", err)
		}

		// One Host suppressed: the other is applied and only it counts an attempt.
		if _, err := f.service.PauseConfigEnforcement(ctx, f.operator, "enforced", resource.PauseSuppression, hosts[0], time.Time{}, now.Add(24*time.Hour), "debugging web-a"); err != nil {
			t.Fatal(err)
		}
		got, _ := enforceRound(t, f, assignment, at.Add(time.Hour), drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceApplying || got.Operations != 1 {
			t.Fatalf("one Host suppressed = %+v", got)
		}
		counts := attemptsOf(t, f, assignment)
		if counts[string(hosts[0])+"/motd"] != 0 || counts[string(hosts[1])+"/motd"] != 1 {
			t.Fatalf("attempts = %v", counts)
		}

		for _, action := range []string{domain.AuditConfigAssignmentEnforcementPaused, domain.AuditConfigAssignmentEnforcementResumed} {
			if events := auditActions(t, f, action); len(events) == 0 {
				t.Fatalf("no %s audit event", action)
			}
		}
	})
}

func TestPauseConfigEnforcementValidation(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setDependency(t, f.service, "identities", f.stores.Access)
		approvalHosts(t, f, 1)
		enforcing(t, f, "motd")
		now := time.Now().UTC()
		pause := func(p domain.Principal, kind string, host resource.ID, start, end time.Time, reason string) error {
			_, err := f.service.PauseConfigEnforcement(ctx, p, "enforced", kind, host, start, end, reason)
			return err
		}
		invalid := map[string]error{
			"no reason":         pause(f.operator, resource.PauseSuppression, "", time.Time{}, now.Add(time.Hour), " "),
			"control character": pause(f.operator, resource.PauseSuppression, "", time.Time{}, now.Add(time.Hour), "a\nb"),
			"long reason":       pause(f.operator, resource.PauseSuppression, "", time.Time{}, now.Add(time.Hour), strings.Repeat("x", 201)),
			"ended already":     pause(f.operator, resource.PauseSuppression, "", time.Time{}, now.Add(-time.Hour), "late"),
			"suppression 31d":   pause(f.operator, resource.PauseSuppression, "", time.Time{}, now.Add(31*24*time.Hour), "long"),
			"window 8d":         pause(f.operator, resource.PauseWindow, "", now.Add(time.Hour), now.Add(8*24*time.Hour), "long"),
			"window far ahead":  pause(f.operator, resource.PauseWindow, "", now.Add(400*24*time.Hour), now.Add(400*24*time.Hour+time.Hour), "far"),
			"window reversed":   pause(f.operator, resource.PauseWindow, "", now.Add(2*time.Hour), now.Add(time.Hour), "backwards"),
			"window for a host": pause(f.operator, resource.PauseWindow, "9f1f2a6e-6f0c-4a52-9c0a-0b6b3d7a1111", now.Add(time.Hour), now.Add(2*time.Hour), "host"),
			"unknown kind":      pause(f.operator, "forever", "", now, now.Add(time.Hour), "kind"),
			"bad host ID":       pause(f.operator, resource.PauseSuppression, "web-a", time.Time{}, now.Add(time.Hour), "host"),
		}
		for name, err := range invalid {
			if err == nil {
				t.Errorf("%s: accepted", name)
			}
		}
		if err := pause(f.operator, resource.PauseSuppression, "9f1f2a6e-6f0c-4a52-9c0a-0b6b3d7a1111", time.Time{}, now.Add(time.Hour), "gone"); !errors.Is(err, resource.ErrHostNotFound) {
			t.Errorf("unknown host = %v", err)
		}
		if err := pause(f.reader, resource.PauseSuppression, "", time.Time{}, now.Add(time.Hour), "read only"); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("reader = %v", err)
		}
		if _, err := f.service.PauseConfigEnforcement(ctx, f.operator, "missing", resource.PauseSuppression, "", time.Time{}, now.Add(time.Hour), "none"); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
			t.Errorf("unknown assignment = %v", err)
		}
		if _, err := f.service.ListConfigEnforcementPauses(ctx, f.reader, "enforced"); err != nil {
			t.Errorf("reader listing = %v", err)
		}

		// At most 20 pauses that have not ended.
		for i := range resource.MaxPausesPerAssignment {
			if err := pause(f.operator, resource.PauseSuppression, "", time.Time{}, now.Add(time.Hour+time.Duration(i)*time.Minute), "bulk"); err != nil {
				t.Fatalf("pause %d: %v", i, err)
			}
		}
		if err := pause(f.operator, resource.PauseSuppression, "", time.Time{}, now.Add(time.Hour), "one too many"); !errors.Is(err, resource.ErrInvalidResource) {
			t.Errorf("21st pause = %v", err)
		}
	})
}
