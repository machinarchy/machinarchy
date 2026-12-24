package store_test

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Only the agent the Host is bound to now reports for it (finding G3): local
// runs and catalog answers of a replaced or revoked agent are not stored, and
// its queued catalog.install is no longer current.
func testConfigCatalogBinding(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	catalogs := f.stores.ResourceHosts.(resource.ConfigCatalogRepository)
	rows := f.stores.Operations.(resource.CapabilityRepository)
	owner := f.member(t, "catalog-binding-owner", domain.RoleOwner)
	now := time.Now().UTC().Truncate(time.Second)
	profile, revision, err := resource.NewAccessProfile(1, "catalog-agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(1, 0, "catalog-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	enrol := func(seed byte) (string, error) {
		secret, token, err := resource.NewEnrollmentToken("", 0, owner.ID, now)
		if err != nil {
			return "", err
		}
		token.HostID = string(host.Metadata.ID)
		if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
			return "", err
		}
		pub := ed25519.NewKeyFromSeed(append(make([]byte, ed25519.SeedSize-1), seed)).Public().(ed25519.PublicKey)
		agent, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: fmt.Sprintf("catalog-agent-%d", seed), Hostname: "h", PublicKey: pub,
			LeaseID: "lease", LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: time.Now().UTC(), LastSeenAt: now},
			fmt.Sprintf("catalog-request-%d", seed), resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret), Hostname: "h"})
		return agent.ID, err
	}
	mustEnrol := func(seed byte) string {
		t.Helper()
		id, err := enrol(seed)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	configuration := createConfiguration(t, repository, 1, "web-catalog-binding")
	assignment, err := resource.NewConfigAssignment(1, "catalog-binding", resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
		Mode: resource.ModeEnforce, Targets: domain.TargetRule{All: true}, MaxTargets: 5, LocalConvergence: true}, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	command := func(agentID, id string, kind resource.AgentCommandType) resource.AgentCommand {
		return resource.AgentCommand{CommandID: "cmd-" + id, AgentID: agentID, AgentOperationID: "op-" + id, Type: kind,
			Input: []byte(`{}`), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	}
	issue := func(agentID string, n int64) (*resource.ConfigCatalog, resource.AgentCommand) {
		t.Helper()
		install := command(agentID, fmt.Sprintf("binding-install-%d", n), resource.AgentCommandCatalogInstall)
		catalog := &resource.ConfigCatalog{WorkspaceID: 1, AssignmentID: assignment.ID, HostID: host.Metadata.ID, CatalogID: "cat-binding",
			AgentID: agentID, AssignmentVersion: assignment.ResourceVersion, Revision: n, IssuedAt: now, ExpiresAt: now.Add(time.Hour),
			IntervalSeconds: 900, Envelope: []byte(`{}`), Delivery: resource.CatalogInstalling, OperationID: install.AgentOperationID,
			CommandExpiresAt: install.ExpiresAt}
		if err := catalogs.SaveConfigCatalog(ctx, catalog, nil, install); err != nil {
			t.Fatal(err)
		}
		return catalog, install
	}
	localRun := func(agentID, id string, n int64) (bool, error) {
		return catalogs.RecordConfigLocalRun(ctx, &resource.ConfigLocalRun{AgentID: agentID, OperationID: id, CatalogID: "cat-binding",
			CatalogRevision: n, Status: "succeeded", CompletedAt: now, ReceivedAt: now})
	}
	unsettled := func() map[string]bool {
		t.Helper()
		list, err := rows.ListUnsettledAgentCommands(ctx, now, 1000)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, c := range list {
			found[c.CommandID] = true
		}
		return found
	}
	// check asserts what the agent holding catalog can do for the Host.
	check := func(when string, catalog *resource.ConfigCatalog, install resource.AgentCommand, want bool) {
		t.Helper()
		if got, err := rows.BindingCurrent(ctx, install); err != nil || got != want {
			t.Fatalf("%s: install current = %v, %v; want %v", when, got, err, want)
		}
		if got := unsettled()[install.CommandID]; got == want {
			t.Fatalf("%s: install to be dropped = %v", when, got)
		}
		if got, err := localRun(catalog.AgentID, "run-"+when, catalog.Revision); err != nil || got != want {
			t.Fatalf("%s: local run stored = %v, %v; want %v", when, got, err, want)
		}
		if got, err := catalogs.RecordConfigCatalogResult(ctx, catalog.AgentID, catalog.OperationID, true, ""); err != nil || got != want {
			t.Fatalf("%s: catalog answer stored = %v, %v; want %v", when, got, err, want)
		}
		delivery := resource.CatalogInstalling
		if want {
			delivery = resource.CatalogInstalled
		}
		if got, err := catalogs.GetConfigCatalog(ctx, 1, assignment.ID, host.Metadata.ID); err != nil || got.Delivery != delivery {
			t.Fatalf("%s: catalog = %+v, %v; want %s", when, got, err, delivery)
		}
	}

	first := mustEnrol(101)
	catalog, install := issue(first, 1)
	check("bound", catalog, install, true)
	catalog, install = issue(first, 2)
	second := mustEnrol(102)
	check("replaced", catalog, install, false)

	// The removal still goes to the replaced agent, and is not dropped early.
	remove := command(first, "binding-remove", resource.AgentCommandCatalogRemove)
	if err := catalogs.QueueConfigCatalogCommand(ctx, catalog, resource.CatalogRemoving, remove); err != nil {
		t.Fatal(err)
	}
	if current, err := rows.BindingCurrent(ctx, remove); err != nil || !current || unsettled()[remove.CommandID] {
		t.Fatalf("removal current = %v, %v", current, err)
	}

	catalog, install = issue(second, 3)
	check("new agent", catalog, install, true)
	catalog, install = issue(second, 4)
	if err := f.stores.Agents.RevokeAgent(ctx, second, now); err != nil {
		t.Fatal(err)
	}
	check("revoked", catalog, install, false)

	// A replacement at the same moment: nothing is stored after it.
	for n := range int64(5) {
		agentID := mustEnrol(byte(110 + 2*n))
		issue(agentID, 10+n)
		var wait sync.WaitGroup
		var enrolErr, runErr error
		wait.Go(func() { _, enrolErr = enrol(byte(111 + 2*n)) })
		wait.Go(func() { _, runErr = localRun(agentID, fmt.Sprintf("race-%d", n), 10+n) })
		wait.Wait()
		if enrolErr != nil || runErr != nil {
			t.Fatalf("race: %v, %v", enrolErr, runErr)
		}
		if stored, err := localRun(agentID, fmt.Sprintf("after-race-%d", n), 10+n); err != nil || stored {
			t.Fatalf("after the replacement: stored = %v, %v", stored, err)
		}
	}
}
