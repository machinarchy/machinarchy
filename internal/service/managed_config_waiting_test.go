package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// An assignment may come before its first server, but only when that is asked
// for, and only where the caller has the rights (ADR-128 §3).
func TestAssignmentWaitsForItsFirstHost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	s := f.service
	configuration, err := s.CreateConfiguration(ctx, f.operator, "motd", configDocument("hello"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := func(selector string) resource.ConfigAssignmentSpec {
		out := detect(configuration.ID, 1, 5)
		out.Targets, out.WaitForHosts = domain.TargetRule{Selector: selector}, true
		return out
	}

	unasked := spec("environment=staging,tier=new")
	unasked.WaitForHosts = false
	if _, err := s.CreateConfigAssignment(ctx, f.owner, "new", unasked, ""); !errors.Is(err, errRuleMatchesNoHosts) {
		t.Fatalf("without asking = %v, want the refusal of before", err)
	}
	for name, selector := range map[string]string{"no environment": "tier=new", "a pattern": "environment=stag*,tier=new", "an unknown one": "environment=stagin,tier=new"} {
		if _, err := s.CreateConfigAssignment(ctx, f.owner, "refused", spec(selector), ""); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s = %v", name, err)
		}
	}
	// Rights in staging alone do not reach production.
	_, err = s.CreateConfigAssignment(ctx, f.member, "production", spec("environment=production,tier=new"), "")
	wantMissing(t, "waiting in production", err, "production")
	token := tokenOf(f.operator)
	token.TokenEnvironments = map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	if _, err = s.CreateConfigAssignment(ctx, token, "production", spec("environment=production,tier=new"), ""); !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), "there is no environment") {
		t.Errorf("a token for staging learns about production: %v", err)
	}
	if _, err := s.CreateConfigAssignment(ctx, f.reader, "reader", spec("environment=staging,tier=new"), ""); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("a reader = %v", err)
	}

	waiting, err := s.CreateConfigAssignment(ctx, f.member, "new", spec("environment=Staging,tier=new"), "")
	if err != nil {
		t.Fatal(err)
	}
	if read, err := s.GetConfigAssignment(ctx, f.owner, "new"); err != nil || !read.WaitingForHosts {
		t.Fatalf("shown = %+v, %v", read, err)
	}
	// While no host matches, it belongs to who saved it and to who has the rights everywhere.
	inProduction, err := s.CreateConfigAssignment(ctx, f.owner, "production", spec("environment=production,tier=new"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteConfigAssignment(ctx, f.member, inProduction.ID, 1); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("delete what waits in production = %v", err)
	}
	colleague := f.reader
	colleague.UserID, colleague.EnvironmentRoles = f.owner.UserID, map[int]domain.Role{f.staging.ID: domain.RoleOperator}
	change := spec("environment=staging,tier=new")
	change.MaxTargets = 6
	if _, err := s.UpdateConfigAssignment(ctx, colleague, waiting.ID, 1, change, ""); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("a colleague with rights in staging = %v", err)
	}
	if waiting, err = s.UpdateConfigAssignment(ctx, f.member, waiting.ID, 1, change, ""); err != nil {
		t.Fatalf("who saved it = %v", err)
	}
	if waiting, err = s.UpdateConfigAssignment(ctx, f.owner, waiting.ID, 2, change, ""); err != nil {
		t.Fatalf("an owner = %v", err)
	}

	// The check leaves it out, as often as it comes by, until there is a host.
	history := f.stores.ResourceHosts.(resource.ConfigReconciliationRepository)
	now := time.Now().UTC()
	for range 2 {
		if entry, err := s.CheckConfigAssignment(ctx, waiting, now); err != nil || entry != nil {
			t.Fatalf("check while it waits = %+v, %v", entry, err)
		}
	}
	if list, err := history.ListConfigReconciliations(ctx, waiting.WorkspaceID, waiting.ID, 10); err != nil || len(list) != 0 {
		t.Fatalf("history while it waits = %+v, %v", list, err)
	}
	first, err := s.GetHost(ctx, f.owner, f.stagingHost)
	if err != nil {
		t.Fatal(err)
	}
	host, err := s.CreateHostInEnvironment(ctx, f.owner, f.staging.ID, "new-1", map[string]string{"tier": "new"}, first.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if read, err := s.GetConfigAssignment(ctx, f.owner, "new"); err != nil || read.WaitingForHosts {
		t.Fatalf("shown with a host = %+v, %v", read, err)
	}
	entry, err := s.CheckConfigAssignment(ctx, waiting, now)
	if err != nil || entry == nil || entry.Outcome != resource.ReconcileObserving {
		t.Fatalf("check with a host = %+v, %v", entry, err)
	}
	// Once it had a check, an empty rule means that its hosts are gone, and the check says so.
	if _, err := s.SetHostLabels(ctx, f.owner, host.Metadata.ID, host.Metadata.Revision, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if entry, err = s.CheckConfigAssignment(ctx, waiting, now); err != nil || entry == nil || entry.Outcome != resource.ReconcileRefused {
		t.Fatalf("check after its hosts are gone = %+v, %v", entry, err)
	}
}

func TestWaitingAssignmentInProtectedEnvironment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	yes := true
	if _, err := f.stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{WorkspaceID: f.owner.WorkspaceID, ID: f.production.ID, Name: "production", Protected: &yes}); err != nil {
		t.Fatal(err)
	}
	configuration, err := f.service.CreateConfiguration(ctx, f.operator, "motd", configDocument("hello"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, 5)
	spec.Targets, spec.WaitForHosts = domain.TargetRule{Selector: "environment=production,tier=new"}, true
	// Only the name that is stored with it counts.
	_, err = f.service.CreateConfigAssignment(domain.WithConfirmedEnvironments(ctx, []string{"production"}), f.owner, "new", spec, "")
	requireProtected(t, err, "production")
	spec.ConfirmEnvironment = []string{"production"}
	if _, err = f.service.CreateConfigAssignment(ctx, f.owner, "new", spec, ""); err != nil {
		t.Fatal(err)
	}
}

// An owner accepts the exact hosts of a secret, so such a revision cannot wait.
func TestSecretRevisionCannotWaitForHosts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	item, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "app-key", Purpose: secrets.PurposeConfigurationItem, Value: "never-echoed-value"})
	if err != nil {
		t.Fatal(err)
	}
	configuration, err := f.service.CreateConfiguration(ctx, f.owner, "key", secretDocument(item.ID, 1), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, 5)
	spec.Targets, spec.WaitForHosts = domain.TargetRule{Selector: "environment=staging,tier=new"}, true
	set, err := f.service.PreviewTargets(ctx, f.owner, spec.Targets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CreateConfigAssignment(ctx, f.owner, "key", spec, set.TargetsHash); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("a secret that waits = %v", err)
	}
}
