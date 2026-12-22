package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Every promotion and rollback is a plan with an audit trail (ADR-094 §5).
func TestConfigPromotionAndRollbackArePlansWithAnAuditTrail(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 2)
		configuration, err := s.CreateConfiguration(ctx, f.operator, "motd", configDocument("one"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i, content := range []string{"two", "three"} {
			if _, err := s.PublishConfigurationRevision(ctx, f.operator, configuration.ID, uint64(i+1), configDocument(content), nil, nil, false); err != nil {
				t.Fatal(err)
			}
		}
		// Two assignments of one Host each, so that neither plan finds a
		// conflict.
		assign := func(name, host string, configuration resource.ID, revision uint64) *resource.ConfigAssignment {
			t.Helper()
			spec := detect(configuration, revision, 1)
			spec.Targets = domain.TargetRule{Include: []string{host}}
			assignment, err := s.CreateConfigAssignment(ctx, f.operator, name, spec, "")
			if err != nil {
				t.Fatal(err)
			}
			return assignment
		}
		production := assign("motd", "web-a", configuration.ID, 1)
		staging := assign("staging", "web-b", configuration.ID, 2)
		other, err := s.CreateConfiguration(ctx, f.operator, "other", configDocument("else"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		unrelated := assign("unrelated", "web-b", other.ID, 1)
		request := func(version uint64) ConfigMoveRequest { return ConfigMoveRequest{ExpectedResourceVersion: version} }
		unchanged := func(what string, version, revision uint64) {
			t.Helper()
			got, err := s.GetConfigAssignment(ctx, f.operator, "motd")
			if err != nil || got.ResourceVersion != version || got.Revision != revision {
				t.Fatalf("after %s = %+v, %v", what, got, err)
			}
		}

		// Refused before anything changes.
		for what, refused := range map[string]struct {
			move func() (*ConfigMove, error)
			want error
		}{
			"a reader": {func() (*ConfigMove, error) {
				return s.PromoteConfigAssignment(ctx, f.reader, production.ID, "staging", request(1))
			}, domain.ErrPermissionDenied},
			"a stale version": {func() (*ConfigMove, error) {
				return s.PromoteConfigAssignment(ctx, f.operator, production.ID, "staging", request(9))
			}, resource.ErrConflict},
			"another configuration": {func() (*ConfigMove, error) {
				return s.PromoteConfigAssignment(ctx, f.operator, production.ID, string(unrelated.ID), request(1))
			}, domain.ErrInvalidInput},
			"an unknown source": {func() (*ConfigMove, error) {
				return s.PromoteConfigAssignment(ctx, f.operator, production.ID, "missing", request(1))
			}, resource.ErrConfigAssignmentNotFound},
			"the pinned revision": {func() (*ConfigMove, error) {
				return s.RollbackConfigAssignment(ctx, f.operator, production.ID, 1, "", request(1))
			}, domain.ErrInvalidInput},
			"a later revision": {func() (*ConfigMove, error) {
				return s.RollbackConfigAssignment(ctx, f.operator, production.ID, 3, "", request(1))
			}, domain.ErrInvalidInput},
		} {
			if moved, err := refused.move(); !errors.Is(err, refused.want) || moved != nil {
				t.Fatalf("%s = %+v, %v, want %v", what, moved, err, refused.want)
			}
		}
		unchanged("refusals", 1, 1)

		promoted, err := s.PromoteConfigAssignment(ctx, f.operator, production.ID, "staging", request(1))
		if err != nil || promoted.PlanError != nil || promoted.Plan == nil {
			t.Fatalf("promote = %+v, %v", promoted, err)
		}
		if promoted.Assignment.Revision != 2 || promoted.Plan.Revision != 2 || promoted.Plan.AssignmentVersion != promoted.Assignment.ResourceVersion {
			t.Fatalf("promoted = %+v, plan %+v", promoted.Assignment, promoted.Plan)
		}

		// While that plan is unfinished the assignment does not move.
		if _, err := s.RollbackConfigAssignment(ctx, f.operator, production.ID, 1, "", request(2)); !errors.Is(err, resource.ErrConfigPlanInProgress) {
			t.Fatalf("rollback during a plan = %v", err)
		}
		unchanged("an unfinished plan", 2, 2)
		done := map[resource.ID]bool{}
		for _, host := range promoted.Plan.Hosts {
			if id := host.OperationID; id != "" && !done[id] {
				done[id] = true
				finishObserve(t, f, id, answerWith(drifted("motd")))
			}
		}

		first, err := s.GetConfigurationRevision(ctx, f.operator, "motd", 1)
		if err != nil {
			t.Fatal(err)
		}
		back, err := s.RollbackConfigAssignment(ctx, f.operator, production.ID, 0, "sha256:"+first.SHA256, request(2))
		if err != nil || back.PlanError != nil || back.Plan == nil || back.Plan.Revision != 1 {
			t.Fatalf("rollback = %+v, %v", back, err)
		}

		events := auditActions(t, f, domain.AuditConfigAssignmentPromoted)
		if len(events) != 1 {
			t.Fatalf("promotion events = %+v", events)
		}
		second, err := s.GetConfigurationRevision(ctx, f.operator, "motd", 2)
		if err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"from_revision": "1", "revision": "2", "sha256": second.SHA256,
			"source_assignment_id": string(staging.ID), "source_resource_version": "1"} {
			if got := events[0].Details[key]; got != want {
				t.Errorf("promotion %s = %q, want %q", key, got, want)
			}
		}
		events = auditActions(t, f, domain.AuditConfigAssignmentRolledBack)
		if len(events) != 1 || events[0].Details["from_revision"] != "2" || events[0].Details["revision"] != "1" || events[0].Details["sha256"] != first.SHA256 {
			t.Fatalf("rollback events = %+v", events)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentUpdated); len(events) != 0 {
			t.Fatalf("a move was also audited as an update: %+v", events)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentPlanned); len(events) != 2 {
			t.Fatalf("plan events = %+v", events)
		}
	})
}
