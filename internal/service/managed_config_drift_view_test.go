package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func hostDrift(view *ConfigDriftView, id resource.ID) ConfigDriftHostView {
	for _, host := range view.Hosts {
		if host.HostID == id {
			return host
		}
	}
	return ConfigDriftHostView{}
}

func TestConfigDriftClassification(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 3)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")

		// Nothing is known before the first check.
		view, err := s.GetConfigAssignmentDrift(ctx, f.reader, assignment.Name)
		if err != nil || view.State != DriftUnknown || view.CheckedAt != nil || len(view.History) != 0 {
			t.Fatalf("before any check = %+v, %v", view, err)
		}

		entry, err := s.CheckConfigAssignment(ctx, assignment, time.Now().UTC())
		if err != nil || entry == nil {
			t.Fatalf("check = %+v, %v", entry, err)
		}
		if view, err = s.GetConfigAssignmentDrift(ctx, f.reader, assignment.Name); err != nil || view.State != DriftChecking {
			t.Fatalf("while checking = %+v, %v", view, err)
		}

		// One Host differs, one matches, one failed to answer: drift outranks the error.
		plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		done := map[resource.ID]bool{}
		for _, host := range plan.Hosts {
			if done[host.OperationID] {
				continue
			}
			done[host.OperationID] = true
			finishObserve(t, f, host.OperationID, func(id resource.ID) (resource.TargetState, resource.TargetResult) {
				switch id {
				case hosts[0]:
					return answerWith(drifted("motd"))(id)
				case hosts[1]:
					return answerWith(compliant("motd"))(id)
				}
				return resource.TargetFailed, resource.TargetResult{ErrorClass: "unreachable"}
			})
		}
		view, err = s.GetConfigAssignmentDrift(ctx, f.reader, assignment.Name)
		if err != nil || view.State != DriftDrifted || view.PlanID != entry.PlanID || view.CheckedAt == nil || len(view.History) != 1 {
			t.Fatalf("after the check = %+v, %v", view, err)
		}
		if h := hostDrift(view, hosts[0]); h.State != DriftDrifted || !slices.Equal(h.DriftedItems, []string{"motd"}) {
			t.Fatalf("drifted host = %+v", h)
		}
		if h := hostDrift(view, hosts[1]); h.State != DriftCompliant || len(h.DriftedItems) != 0 {
			t.Fatalf("compliant host = %+v", h)
		}
		if h := hostDrift(view, hosts[2]); h.State != DriftError || h.ErrorClass != "unreachable" {
			t.Fatalf("failed host = %+v", h)
		}

		// A Host is told what the checks found on it; readers see classes only.
		for id, want := range map[resource.ID]string{hosts[0]: DriftDrifted, hosts[1]: DriftCompliant, hosts[2]: DriftError} {
			got, err := s.GetHostDrift(ctx, f.reader, id)
			if err != nil || got.State != want || len(got.Assignments) != 1 || got.Assignments[0].AssignmentName != "motd" {
				t.Fatalf("host %s = %+v, %v", id, got, err)
			}
		}
		if _, err := s.GetHostDrift(ctx, f.reader, "00000000-0000-4000-8000-000000000000"); !errors.Is(err, resource.ErrHostNotFound) {
			t.Fatalf("unknown host = %v", err)
		}
		for name, principal := range map[string]domain.Principal{"nobody": {}} {
			if _, err := s.GetConfigAssignmentDrift(ctx, principal, assignment.Name); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Fatalf("%s drift = %v", name, err)
			}
			if _, err := s.GetHostDrift(ctx, principal, hosts[0]); !errors.Is(err, domain.ErrPermissionDenied) {
				t.Fatalf("%s host drift = %v", name, err)
			}
		}

		// An edit of the assignment replaces what the check found: it is acknowledged.
		spec := detect(assignment.ConfigurationID, 1, 5)
		spec.Targets = domain.TargetRule{All: true}
		if _, err := s.UpdateConfigAssignment(ctx, f.owner, assignment.ID, assignment.ResourceVersion, spec, ""); err != nil {
			t.Fatal(err)
		}
		if view, err = s.GetConfigAssignmentDrift(ctx, f.reader, assignment.Name); err != nil || view.State != DriftAcknowledged ||
			hostDrift(view, hosts[0]).State != DriftAcknowledged || view.CheckedVersion == view.AssignmentVersion {
			t.Fatalf("after an edit = %+v, %v", view, err)
		}
	})
}

func TestConfigDriftRefusedCheckIsAnError(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		approvalHosts(t, f, 1)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		empty, err := resource.NewConfigAssignment(assignment.WorkspaceID, "nothing", resource.ConfigAssignmentSpec{ConfigurationID: assignment.ConfigurationID,
			Revision: 1, Targets: domain.TargetRule{Selector: "role=nowhere"}, MaxTargets: 5}, f.operator.UserID, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.(resource.ConfigurationRepository).CreateConfigAssignment(ctx, empty); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.CheckConfigAssignment(ctx, empty, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		view, err := f.service.GetConfigAssignmentDrift(ctx, f.reader, "nothing")
		if err != nil || view.State != DriftError || view.Message == "" || len(view.Hosts) != 0 {
			t.Fatalf("refused = %+v, %v", view, err)
		}
	})
}

func TestWorseDrift(t *testing.T) {
	t.Parallel()
	if got := worseDrift(DriftCompliant, DriftDrifted); got != DriftDrifted {
		t.Fatalf("drift outranks compliant: %s", got)
	}
	if got := worseDrift(DriftError, DriftCompliant); got != DriftError {
		t.Fatalf("error outranks compliant: %s", got)
	}
	if got := worseDrift(DriftUnknown, DriftCompliant); got != DriftCompliant {
		t.Fatalf("compliant outranks unknown: %s", got)
	}
}
