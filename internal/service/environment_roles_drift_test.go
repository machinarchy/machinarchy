package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A drift check reads no host while the roles of the assignment's saver do not
// cover every matched one; it is recorded as refused and names the environment
// (ADR-112 §4).
func TestDriftCheckFollowsSaverRoles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStoredEnvFixture(t)
	s := f.service
	history := f.stores.ResourceHosts.(resource.ConfigReconciliationRepository)
	label := func(id resource.ID, labels map[string]string) {
		t.Helper()
		host, err := s.GetHost(ctx, f.owner, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetHostLabels(ctx, f.owner, id, host.Metadata.Revision, labels); err != nil {
			t.Fatal(err)
		}
	}
	web := map[string]string{"tier": "web"}
	label(f.stagingHost, web)
	configuration, err := s.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, 5)
	spec.Targets = domain.TargetRule{Selector: "tier=web"}
	assignment, err := s.CreateConfigAssignment(ctx, f.member, "mine", spec, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	planned := func() int { return len(auditActions(t, f.managedFixture, domain.AuditConfigAssignmentPlanned)) }
	refused := func(what string, environments ...string) {
		t.Helper()
		before := planned()
		now = now.Add(time.Hour)
		entry, err := s.CheckConfigAssignment(ctx, assignment, now)
		if err != nil || entry == nil || entry.Outcome != resource.ReconcileRefused || entry.PlanID != "" {
			t.Fatalf("%s = %+v, %v; want a refusal", what, entry, err)
		}
		for _, name := range []string{"staging", "production"} {
			if strings.Contains(entry.Message, name) != slices.Contains(environments, name) {
				t.Fatalf("%s says %q, want it to name %v only", what, entry.Message, environments)
			}
		}
		if after := planned(); after != before {
			t.Fatalf("%s planned a check: %d plans, had %d", what, after, before)
		}
		list, err := history.ListConfigReconciliations(ctx, assignment.WorkspaceID, assignment.ID, 1)
		if err != nil || len(list) != 1 || list[0].ID != entry.ID {
			t.Fatalf("%s: history = %+v, %v", what, list, err)
		}
	}

	// A production host joins the rule: not even the staging host is read.
	label(f.productionHost, web)
	refused("a host from another environment", "production")

	// The saver loses the last role.
	label(f.productionHost, map[string]string{})
	if err := f.stores.Users.ClearMemberEnvironmentRole(ctx, f.owner.WorkspaceID, f.member.UserID, f.staging.ID); err != nil {
		t.Fatal(err)
	}
	refused("a saver without a role", "staging")

	// With the role back and the other host gone from the rule, checks go on.
	if err := f.stores.Users.SetMemberEnvironmentRole(ctx, f.owner.WorkspaceID, f.member.UserID, f.staging.ID, domain.RoleOperator); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	entry, err := s.CheckConfigAssignment(ctx, assignment, now)
	if err != nil || entry == nil || entry.Outcome != resource.ReconcileObserving {
		t.Fatalf("check with the role = %+v, %v", entry, err)
	}
	plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
	if err != nil || len(plan.Hosts) != 1 || plan.Hosts[0].Target.HostID != f.stagingHost || plan.CreatedBy != (resource.ActorRef{}) {
		t.Fatalf("plan = %+v, %v", plan, err)
	}

	// A failed read of the saver is an error to try again, not a refusal.
	setDependency(t, s, "identities", &failingIdentities{ScheduleIdentities: f.stores.Access, err: errors.New("storage is down")})
	if entry, err := s.CheckConfigAssignment(ctx, assignment, now.Add(time.Hour)); err == nil || entry != nil {
		t.Fatalf("check while storage is down = %+v, %v", entry, err)
	}
	setDependency(t, s, "identities", f.stores.Access)

	// A saver who left the workspace covers nothing.
	if err := f.stores.Users.RemoveWorkspaceMember(ctx, f.owner.WorkspaceID, f.member.UserID); err != nil {
		t.Fatal(err)
	}
	refused("a saver who left", "staging")
}

// The API token an assignment was saved with may run out: the check judges the
// person, whose roles still cover the host.
func TestDriftCheckOutlivesTheSaversToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStoredEnvFixture(t)
	configuration, err := f.service.CreateConfiguration(ctx, f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	withToken := f.operator
	withToken.APITokenID = 4711 // no such token is stored any more
	assignment, err := f.service.CreateConfigAssignment(ctx, withToken, "by-token", detect(configuration.ID, 1, 5), "")
	if err != nil {
		t.Fatal(err)
	}
	if assignment.UpdatedByTokenID != 4711 {
		t.Fatalf("saved by token %d", assignment.UpdatedByTokenID)
	}
	entry, err := f.service.CheckConfigAssignment(ctx, assignment, time.Now().UTC())
	if err != nil || entry == nil || entry.Outcome != resource.ReconcileObserving {
		t.Fatalf("check = %+v, %v", entry, err)
	}
}
