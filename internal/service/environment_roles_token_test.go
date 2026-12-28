package service

import (
	"context"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// storedToken makes a real API token of user, limited to environments when
// there are any, and returns the principal of its requests.
func storedToken(t *testing.T, f *envFixture, user domain.Principal, name, only string, environments ...string) domain.Principal {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	expires := now.Add(24 * time.Hour)
	token := &domain.APIToken{UserID: user.UserID, WorkspaceID: user.WorkspaceID, Name: name, Role: domain.RoleOperator,
		TokenHash: (name + strings.Repeat("0", 64))[:64], CreatedAt: now, ExpiresAt: &expires, Only: only}
	for _, environment := range environments {
		token.Environments = append(token.Environments, domain.TokenEnvironment{Environment: environment})
	}
	if err := f.stores.Access.CreateAPIToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	principal, err := f.stores.Access.ResolveAPIToken(ctx, token.TokenHash)
	if err != nil {
		t.Fatal(err)
	}
	return *principal
}

func moveToProduction(t *testing.T, f *envFixture, id resource.ID) {
	t.Helper()
	ctx := context.Background()
	host, err := f.service.GetHost(ctx, f.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{WorkspaceID: f.owner.WorkspaceID, ID: id,
		ExpectedRevision: host.Metadata.Revision, Name: host.Metadata.Name, EnvironmentID: f.production.ID, Labels: host.Metadata.Labels, Now: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
}

// Stored work of a limited token has the limits that the token's requests have,
// whatever its creator may do (ADR-111 §5, §6).
func TestStoredTokenKeepsItsLimits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStoredEnvFixture(t)
	actors := f.service.actorDirectory
	stored := func(token domain.Principal) (domain.Principal, string) {
		t.Helper()
		principal, reason, err := actors.storedPrincipal(ctx, token.UserID, token.APITokenID, token.WorkspaceID, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return principal, reason
	}
	missing := func(principal domain.Principal, hosts ...resource.ID) string {
		t.Helper()
		text, err := actors.storedMissing(ctx, principal, hosts, domain.PermissionInventoryWrite, domain.PermissionRunsExecute)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}

	limited := storedToken(t, f, f.owner, "limited", domain.TokenOnlyImport, "staging")
	principal, reason := stored(limited)
	if reason != "" || !principal.Scoped() || principal.Role != limited.Role || principal.TokenOnly != domain.TokenOnlyImport ||
		!maps.Equal(principal.TokenEnvironments, limited.TokenEnvironments) {
		t.Fatalf("stored = %+v, %q; its requests have %+v", principal, reason, limited)
	}
	if got := missing(principal, f.stagingHost); got != "" {
		t.Errorf("in its environment: %q", got)
	}
	if got := missing(principal, f.stagingHost, f.productionHost); !strings.Contains(got, "production") || strings.Contains(got, "staging") {
		t.Errorf("outside its environment: %q", got)
	}

	// A token without a list still reaches every environment.
	principal, reason = stored(storedToken(t, f, f.owner, "open", ""))
	if reason != "" || principal.Scoped() || missing(principal, f.stagingHost, f.productionHost) != "" {
		t.Errorf("a token without limits = %+v, %q", principal, reason)
	}

	// A token whose environments are all gone is limited to nothing.
	if err := f.stores.Environments.CreateEnvironment(ctx, &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "short"}); err != nil {
		t.Fatal(err)
	}
	gone := storedToken(t, f, f.owner, "gone", "", "short")
	for id := range gone.TokenEnvironments {
		if err := f.stores.Environments.DeleteEnvironment(ctx, f.owner.WorkspaceID, id); err != nil {
			t.Fatal(err)
		}
	}
	if principal, reason = stored(gone); reason != "permission_lost" || !principal.Scoped() || principal.AllowsSomewhere(domain.PermissionInventoryRead) {
		t.Errorf("a token whose environments are gone = %+v, %q", principal, reason)
	}

	// The creator's role now is the most that the token has.
	lowered := storedToken(t, f, f.operator, "lowered", "", "staging")
	if _, reason = stored(lowered); reason != "" {
		t.Fatalf("before: %q", reason)
	}
	if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, f.owner.WorkspaceID, f.operator.UserID, domain.RoleReader, 0); err != nil {
		t.Fatal(err)
	}
	if _, reason = stored(lowered); reason != "permission_lost" {
		t.Errorf("after its creator became a reader: %q", reason)
	}
}

// A host that left the environment is not changed any more in the name of a
// member, nor of a token, that has rights only there.
func TestEnforcementStaysInTheSaversEnvironments(t *testing.T) {
	t.Parallel()
	for _, who := range []string{"member", "token"} {
		t.Run(who, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			f := newStoredEnvFixture(t)
			saver := f.member
			if who == "token" {
				saver = storedToken(t, f, f.owner, "ci", domain.TokenOnlyImport, "staging")
			}
			configuration, err := f.service.CreateConfiguration(ctx, f.operator, "hand", fileDocument("motd"), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			spec := detect(configuration.ID, 1, 5)
			spec.Targets = domain.TargetRule{Include: []string{string(f.stagingHost)}}
			if _, err = f.service.CreateConfigAssignment(ctx, f.operator, "hand", spec, ""); err != nil {
				t.Fatal(err)
			}
			mustImport(t, f.managedFixture, saver, oneFile("name: mine\nassignments: [{name: hand, config: hand, env: staging, targets: staging-1, maxTargets: 5, mode: enforce}]\n"))
			assignment, err := f.service.GetConfigAssignment(ctx, f.owner, "hand")
			if err != nil || assignment.UpdatedBy != saver.UserID || assignment.UpdatedByTokenID != saver.APITokenID {
				t.Fatalf("assignment = %+v, %v", assignment, err)
			}
			moveToProduction(t, f, f.stagingHost)
			at := time.Now().UTC().Add(time.Hour / 2)
			if who == "member" {
				entry, err := f.service.CheckConfigAssignment(ctx, assignment, at)
				if err != nil || entry.Outcome != resource.ReconcileRefused || !strings.Contains(entry.Message, "production") {
					t.Fatalf("check = %+v, %v", entry, err)
				}
			} else if result, _ := enforceRound(t, f.managedFixture, assignment, at, drifted("motd")); result == nil ||
				result.Outcome != resource.EnforceHeld || !strings.Contains(result.Message, "production") {
				t.Fatalf("enforcement = %+v", result)
			}
			if applied := auditActions(t, f.managedFixture, domain.AuditConfigAssignmentApplied); len(applied) != 0 {
				t.Fatalf("applied: %+v", applied)
			}
		})
	}
}

// The other stored work asks the same question: a schedule of a limited token
// does not run on a host that left its environment.
func TestStoredScheduleOfALimitedToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStoredEnvFixture(t)
	token := storedToken(t, f, f.owner, "nightly", "", "staging")
	schedule, err := f.service.CreateSchedule(ctx, token, "nightly", scheduleSpec([]string{"uptime"}, f.stagingHost), "")
	if err != nil {
		t.Fatal(err)
	}
	firing, err := f.service.FireSchedule(ctx, f.owner.WorkspaceID, schedule.ID, *schedule.Status.NextFireAt)
	if err != nil || firing == nil || firing.Outcome != resource.FiringFired {
		t.Fatalf("in its environment = %+v, %v", firing, err)
	}
	other, err := f.service.CreateSchedule(ctx, token, "other", scheduleSpec([]string{"uptime"}, f.stagingHost), "")
	if err != nil {
		t.Fatal(err)
	}
	moveToProduction(t, f, f.stagingHost)
	firing, err = f.service.FireSchedule(ctx, f.owner.WorkspaceID, other.ID, *other.Status.NextFireAt)
	if err != nil || firing == nil || firing.Outcome == resource.FiringFired || firing.OperationID != "" {
		t.Fatalf("after the host moved = %+v, %v", firing, err)
	}
}
