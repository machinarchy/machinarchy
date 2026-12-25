package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// catalogFixture lets the service issue catalogs for agent Hosts.
func catalogFixture(t *testing.T, f *managedFixture, hosts int) ed25519.PublicKey {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	setDependency(t, f.service, "identities", f.stores.Access)
	setDependency(t, f.service, "agentBindings", &boundAgent{agent: &resource.Agent{ID: "agent-1"}})
	f.service.catalogSigner = private
	bindAgent(t, f, "agent-1", approvalHosts(t, f, hosts)[0])
	return public
}

// bindAgent enrols agentID for the Host: the store keeps only what the agent a
// Host is bound to reports.
func bindAgent(t *testing.T, f *managedFixture, agentID string, hostID resource.ID) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	secret, token, err := resource.NewEnrollmentToken("", 0, f.owner.UserID, now)
	if err != nil {
		t.Fatal(err)
	}
	token.HostID = string(hostID)
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	key, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: agentID, Hostname: "h", PublicKey: key, LeaseID: "lease",
		LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now}, "request-"+agentID,
		resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret), Hostname: "h"}); err != nil {
		t.Fatal(err)
	}
}

func localAssignment(t *testing.T, f *managedFixture, mutate func(*resource.ConfigAssignmentSpec)) *resource.ConfigAssignment {
	t.Helper()
	ctx := context.Background()
	created, err := f.service.CreateConfiguration(ctx, f.operator, "local", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(created.ID, 1, 10)
	spec.Mode, spec.LocalConvergence = resource.ModeEnforce, true
	if mutate != nil {
		mutate(&spec)
	}
	assignment, err := f.service.CreateConfigAssignment(ctx, f.operator, "local", spec, "")
	if err != nil {
		t.Fatal(err)
	}
	return assignment
}

func openCatalog(t *testing.T, key ed25519.PublicKey, c *resource.ConfigCatalog) agentv1.Catalog {
	t.Helper()
	var out agentv1.Catalog
	if err := agentv1.Open(key, agentv1.KindCatalog, c.Envelope, agentv1.MaxCatalogBytes*2, &out); err != nil {
		t.Fatalf("the stored catalog does not verify: %v", err)
	}
	return out
}

func TestSyncConfigCatalogsIssuesAndResigns(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		key := catalogFixture(t, f, 2)
		assignment := localAssignment(t, f, nil)
		if assignment.LocalIntervalSeconds != 900 || assignment.LocalWindowSeconds != 3600 {
			t.Fatalf("defaults = %d, %d", assignment.LocalIntervalSeconds, assignment.LocalWindowSeconds)
		}
		now := time.Now().UTC().Truncate(time.Second)
		if err := f.service.SyncConfigCatalogs(ctx, f.owner.WorkspaceID, now); err != nil {
			t.Fatal(err)
		}
		list, err := f.service.ConfigCatalogService.catalogs.ListConfigCatalogs(ctx, f.owner.WorkspaceID, assignment.ID)
		if err != nil || len(list) != 2 {
			t.Fatalf("catalogs = %d, %v", len(list), err)
		}
		signed, err := f.service.ConfigCatalogService.catalogs.GetConfigCatalog(ctx, assignment.WorkspaceID, assignment.ID, list[0].HostID)
		if err != nil {
			t.Fatal(err)
		}
		catalog := openCatalog(t, key, signed)
		if catalog.Revision != 1 || catalog.AgentID != "agent-1" || catalog.AssignmentID != string(assignment.ID) || catalog.HostID != string(list[0].HostID) ||
			catalog.Interval() != 15*time.Minute || !catalog.ExpiresAt.Equal(now.Add(time.Hour)) || !catalog.IssuedAt.Equal(now) {
			t.Fatalf("catalog = %+v", catalog)
		}
		if err := catalog.ValidateAt("agent-1", string(list[0].HostID), now); err != nil {
			t.Fatal(err)
		}
		input, err := configv1.DecodeCatalogInput(catalog.Input)
		if err != nil || len(input.Items) != 1 || input.Items[0].ID != "motd" || input.Items[0].Fingerprint != "" {
			t.Fatalf("input = %+v, %v", input, err)
		}

		// Before half the validity nothing is signed again.
		if err := f.service.SyncConfigCatalogs(ctx, f.owner.WorkspaceID, now.Add(20*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if again, _ := f.service.ConfigCatalogService.catalogs.GetConfigCatalog(ctx, assignment.WorkspaceID, assignment.ID, list[0].HostID); again.Revision != 1 {
			t.Fatalf("revision before half the validity = %d", again.Revision)
		}
		// Later a new revision with a new window replaces it.
		later := now.Add(31 * time.Minute)
		if err := f.service.SyncConfigCatalogs(ctx, f.owner.WorkspaceID, later); err != nil {
			t.Fatal(err)
		}
		again, _ := f.service.ConfigCatalogService.catalogs.GetConfigCatalog(ctx, assignment.WorkspaceID, assignment.ID, list[0].HostID)
		if again.Revision != 2 || !again.ExpiresAt.Equal(later.Add(time.Hour)) || openCatalog(t, key, again).Revision != 2 {
			t.Fatalf("re-signed = %+v", again)
		}

		// A change of the assignment is signed at once.
		spec := assignment.ConfigAssignmentSpec
		spec.MaxTargets = 5
		updated, err := f.service.UpdateConfigAssignment(ctx, f.operator, assignment.ID, assignment.ResourceVersion, spec, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := f.service.SyncConfigCatalogs(ctx, f.owner.WorkspaceID, later.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		again, _ = f.service.ConfigCatalogService.catalogs.GetConfigCatalog(ctx, assignment.WorkspaceID, assignment.ID, list[0].HostID)
		if again.Revision != 3 || again.AssignmentVersion != updated.ResourceVersion {
			t.Fatalf("after the update = %+v", again)
		}
	})
}

func TestSyncConfigCatalogsHoldsWhereEnforcementWould(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		catalogFixture(t, f, 2)
		assignment := localAssignment(t, f, nil)
		now := time.Now().UTC().Truncate(time.Second)
		count := func() int {
			list, err := f.service.ConfigCatalogService.catalogs.ListConfigCatalogs(ctx, assignment.WorkspaceID, assignment.ID)
			if err != nil {
				t.Fatal(err)
			}
			return len(list)
		}

		// A maintenance window of the whole assignment issues nothing.
		window, err := f.service.PauseConfigEnforcement(ctx, f.operator, "local", resource.PauseSuppression, "", now, now.Add(time.Hour), "incident")
		if err != nil {
			t.Fatal(err)
		}
		if err := f.service.SyncConfigCatalogs(ctx, assignment.WorkspaceID, now.Add(time.Minute)); err != nil || count() != 0 {
			t.Fatalf("during a suppression: %d catalogs, %v", count(), err)
		}
		if err := f.service.ResumeConfigEnforcement(ctx, f.operator, "local", string(window.ID)); err != nil {
			t.Fatal(err)
		}
		if err := f.service.SyncConfigCatalogs(ctx, assignment.WorkspaceID, now.Add(2*time.Minute)); err != nil || count() != 2 {
			t.Fatalf("after it: %d catalogs, %v", count(), err)
		}
	})
}

func TestSyncConfigCatalogsSkipsHostsWithoutAnAgent(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	catalogFixture(t, f, 1)
	setDependency(t, f.service, "agentBindings", &boundAgent{})
	assignment := localAssignment(t, f, nil)
	if err := f.service.SyncConfigCatalogs(context.Background(), assignment.WorkspaceID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.service.ConfigCatalogService.catalogs.ListConfigCatalogs(context.Background(), assignment.WorkspaceID, assignment.ID); len(list) != 0 {
		t.Fatalf("catalogs = %d", len(list))
	}
}

func TestSyncConfigCatalogsNeedsStandingApprovalWhereRequired(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	ctx := context.Background()
	catalogFixture(t, f, 2)
	// Every apply of two Hosts needs approval, so enforcement does too.
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
	assignment := localAssignment(t, f, nil)
	now := time.Now().UTC()
	if err := f.service.SyncConfigCatalogs(ctx, assignment.WorkspaceID, now); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.service.ConfigCatalogService.catalogs.ListConfigCatalogs(ctx, assignment.WorkspaceID, assignment.ID); len(list) != 0 {
		t.Fatalf("catalogs before an approval = %d", len(list))
	}
	if _, err := f.service.ApproveConfigEnforcement(ctx, f.owner, "local", assignment.ResourceVersion); err != nil {
		t.Fatal(err)
	}
	if err := f.service.SyncConfigCatalogs(ctx, assignment.WorkspaceID, now); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.service.ConfigCatalogService.catalogs.ListConfigCatalogs(ctx, assignment.WorkspaceID, assignment.ID); len(list) != 2 {
		t.Fatalf("catalogs after the approval = %d", len(list))
	}
}

func TestLocalConvergenceNeedsEnforce(t *testing.T) {
	t.Parallel()
	spec := resource.ConfigAssignmentSpec{ConfigurationID: "0b6c2a8e-1f4d-4c3a-9a51-7d2e8f90ab12", Revision: 1, MaxTargets: 1,
		Targets: domain.TargetRule{All: true}, LocalConvergence: true}
	for name, mutate := range map[string]func(*resource.ConfigAssignmentSpec){
		"detect mode":      func(*resource.ConfigAssignmentSpec) {},
		"interval too low": func(s *resource.ConfigAssignmentSpec) { s.Mode, s.LocalIntervalSeconds = resource.ModeEnforce, 60 },
		"interval too high": func(s *resource.ConfigAssignmentSpec) {
			s.Mode, s.LocalIntervalSeconds = resource.ModeEnforce, 2*3600+1
		},
		"window under two intervals": func(s *resource.ConfigAssignmentSpec) {
			s.Mode, s.LocalIntervalSeconds, s.LocalWindowSeconds = resource.ModeEnforce, 900, 1000
		},
		"window over 4h": func(s *resource.ConfigAssignmentSpec) {
			s.Mode, s.LocalWindowSeconds = resource.ModeEnforce, 4*3600+1
		},
		"tuning without the flag": func(s *resource.ConfigAssignmentSpec) {
			s.Mode, s.LocalConvergence, s.LocalWindowSeconds = resource.ModeEnforce, false, 3600
		},
	} {
		s := spec
		mutate(&s)
		if err := s.Validate(); err == nil {
			t.Errorf("%s was accepted: %+v", name, s)
		}
	}
	ok := spec
	ok.Mode = resource.ModeEnforce
	if err := ok.Validate(); err != nil || ok.LocalIntervalSeconds != 900 || ok.LocalWindowSeconds != 3600 {
		t.Fatalf("valid = %+v, %v", ok, err)
	}
	longest := spec
	longest.Mode, longest.LocalIntervalSeconds = resource.ModeEnforce, 2*3600
	if err := longest.Validate(); err != nil || longest.LocalWindowSeconds != 4*3600 {
		t.Fatalf("longest = %+v, %v", longest, err)
	}
	over := spec
	over.Mode, over.LocalWindowSeconds = resource.ModeEnforce, 24*3600
	if err := over.Validate(); !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), "14400") {
		t.Fatalf("refusal = %v", err)
	}
}

func TestCatalogItemsLeaveSecretsOut(t *testing.T) {
	t.Parallel()
	doc := "apiVersion: machinarchy.io/config/v1\nitems:\n" +
		"  - id: motd\n    type: file\n    spec:\n      path: /etc/motd\n      content: hi\n" +
		"  - id: key\n    type: file\n    spec:\n      path: /etc/app.key\n      contentFrom:\n        secret: {id: 0b6c2a8e-1f4d-4c3a-9a51-7d2e8f90ab12, version: 1}\n" +
		"  - id: after-key\n    type: file\n    requires: [key]\n    spec:\n      path: /etc/after\n      content: hi\n" +
		"  - id: after-motd\n    type: file\n    requires: [motd]\n    spec:\n      path: /etc/after-motd\n      content: hi\n" +
		"  - id: shared\n    type: file\n    spec:\n      path: /etc/shared\n      content: hi\n"
	parsed, err := resource.ParseConfigurationDocument([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	items, excluded, err := catalogItems(parsed, []resource.ConfigPlanConflict{{ItemID: "shared"}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, item := range items {
		ids = append(ids, item.ID)
		if item.Fingerprint != "" {
			t.Fatalf("item %s carries a fingerprint", item.ID)
		}
	}
	if !slices.Equal(ids, []string{"motd", "after-motd"}) || !slices.Equal(excluded, []string{"key", "after-key", "shared"}) {
		t.Fatalf("items = %v, excluded = %v", ids, excluded)
	}
	if got := items[1].Requires; !slices.Equal(got, []string{"motd"}) {
		t.Fatalf("requires = %v", got)
	}
}
