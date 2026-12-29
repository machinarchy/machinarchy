package agentgateway_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Catalog commands share the queue of acknowledgements; the agent gets them
// signed, with their input and without the fields of an Operation.
func TestCatalogCommandsAreDelivered(t *testing.T) {
	ctx := context.Background()
	i := sqliteInstallation(t, delivery.Database)
	r := i.start(options{})
	agentID := i.register(r, contractToken)
	now := time.Now().UTC()
	if _, err := r.stores.Users.CreateUser(ctx, "catalog-owner", "owner@example.test", "hash"); err != nil {
		t.Fatal(err)
	}
	assignment := localAssignment(t, r)
	command := resource.AgentCommand{CommandID: "cmd-catalog-0001", AgentID: agentID, AgentOperationID: "op-catalog-0001",
		Type: resource.AgentCommandCatalogRemove, Input: []byte(`{"catalog_id":"cat-1"}`), CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	hostID, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.stores.ResourceHosts.(resource.ConfigCatalogRepository).SaveConfigCatalog(ctx, &resource.ConfigCatalog{WorkspaceID: 1,
		AssignmentID: assignment.ID, HostID: hostID, CatalogID: "cat-1", AgentID: agentID, AssignmentVersion: assignment.ResourceVersion,
		Revision: 1, IssuedAt: now, ExpiresAt: now.Add(time.Hour), IntervalSeconds: 900, Envelope: []byte(`{}`),
		Delivery: resource.CatalogRemoving, OperationID: command.AgentOperationID, CommandExpiresAt: command.ExpiresAt}, nil, command); err != nil {
		t.Fatal(err)
	}
	got := expect(t, r, agentID, command.CommandID)
	if err := got.command.ValidateAt(agentID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := got.command.Validate(); err != nil || got.command.Type != agentv1.CommandCatalogRemove ||
		got.command.OperationID != command.AgentOperationID || string(got.command.Input) != string(command.Input) {
		t.Fatalf("command = %+v, %v", got.command, err)
	}
	got.delivery.Ack()
	none(t, r, agentID)
}

// localAssignment stores an assignment that catalogs can be issued for.
func localAssignment(t *testing.T, r *replica) *resource.ConfigAssignment {
	t.Helper()
	ctx := context.Background()
	parsed, err := resource.ParseConfigurationDocument([]byte("apiVersion: machinarchy.io/config/v1\nitems:\n  - {id: motd, type: file, spec: {path: /etc/motd, content: x}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	configurations := r.stores.ResourceHosts.(resource.ConfigurationRepository)
	configuration, first, err := resource.NewConfiguration(1, "local", parsed, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := configurations.CreateConfiguration(ctx, configuration, first); err != nil {
		t.Fatal(err)
	}
	assignment, err := resource.NewConfigAssignment(1, "local", resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
		Mode: resource.ModeEnforce, Targets: domain.TargetRule{All: true}, MaxTargets: 1, LocalConvergence: true}, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := configurations.CreateConfigAssignment(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	return assignment
}

// A Host's catalog holds its configuration: once the Host has another agent,
// the old one no longer gets a queued install, but is still told to forget
// what it holds (finding G3).
func TestReplacedAgentIsAskedForNothing(t *testing.T) {
	ctx := context.Background()
	i := sqliteInstallation(t, delivery.Database)
	r := i.start(options{})
	var replaced string
	hostID, request := i.request(r, func(hostID string) string {
		replaced = i.register(r, i.hostToken(r, hostID))
		return replaced
	})
	expect(t, r, replaced, request.CommandID).delivery.Ack()
	assignment := localAssignment(t, r)
	catalogs := r.stores.ResourceHosts.(resource.ConfigCatalogRepository)
	issue := func(agentID, id string, revision int64, more ...resource.AgentCommand) resource.AgentCommand {
		t.Helper()
		now := time.Now().UTC()
		install := resource.AgentCommand{CommandID: "cmd-" + id, AgentID: agentID, AgentOperationID: "op-" + id,
			Type: resource.AgentCommandCatalogInstall, Input: []byte(`{}`), CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
		if err := catalogs.SaveConfigCatalog(ctx, &resource.ConfigCatalog{WorkspaceID: 1, AssignmentID: assignment.ID, HostID: resource.ID(hostID),
			CatalogID: "cat-1", AgentID: agentID, AssignmentVersion: assignment.ResourceVersion, Revision: revision, IssuedAt: now,
			ExpiresAt: now.Add(time.Hour), IntervalSeconds: 900, Envelope: []byte(`{}`), Delivery: resource.CatalogInstalling,
			OperationID: install.AgentOperationID, CommandExpiresAt: install.ExpiresAt}, nil, append(more, install)...); err != nil {
			t.Fatal(err)
		}
		return install
	}
	expect(t, r, replaced, issue(replaced, "install-0001", 1).CommandID).delivery.Ack()

	stale := issue(replaced, "install-0002", 2)
	replacement := i.register(r, i.hostToken(r, hostID))
	none(t, r, replaced)
	if got := sends(t, r, replaced, stale.CommandID); got != 0 {
		t.Fatalf("the install was sent %d times to the replaced agent", got)
	}

	now := time.Now().UTC()
	remove := resource.AgentCommand{CommandID: "cmd-remove-0001", AgentID: replaced, AgentOperationID: "op-remove-0001",
		Type: resource.AgentCommandCatalogRemove, Input: []byte(`{"catalog_id":"cat-1"}`), CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	fresh := issue(replacement, "install-0003", 3, remove)
	expect(t, r, replacement, fresh.CommandID).delivery.Ack()
	// The dispatcher's sweep drops the stale install, which frees the queue.
	capabilities := r.stores.Operations.(resource.CapabilityRepository)
	unsettled, err := capabilities.ListUnsettledAgentCommands(ctx, time.Now(), 10)
	if err != nil || len(unsettled) != 1 || unsettled[0].CommandID != stale.CommandID {
		t.Fatalf("unsettled = %+v, %v", unsettled, err)
	}
	if settled, err := capabilities.SettleAgentCommand(ctx, unsettled[0], resource.AgentCommandExpired); err != nil || !settled {
		t.Fatalf("settle = %v, %v", settled, err)
	}
	// The removal was not queued: the replaced agent is revoked, and it stops
	// with everything it does (ADR-134 §5).
	none(t, r, replaced)

	// A catalog of an agent that is revoked later is not asked to be removed
	// either: it says "removed" and not "removing" for hours.
	if err := r.stores.Agents.RevokeAgent(ctx, replacement, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	stored, err := catalogs.GetConfigCatalog(ctx, 1, assignment.ID, resource.ID(hostID))
	if err != nil {
		t.Fatal(err)
	}
	late := resource.AgentCommand{CommandID: "cmd-remove-0002", AgentID: replacement, AgentOperationID: "op-remove-0002",
		Type: resource.AgentCommandCatalogRemove, Input: []byte(`{"catalog_id":"cat-1"}`), CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	if err := catalogs.QueueConfigCatalogCommand(ctx, stored, resource.CatalogRemoving, late); err != nil {
		t.Fatal(err)
	}
	if after, err := catalogs.GetConfigCatalog(ctx, 1, assignment.ID, resource.ID(hostID)); err != nil || after.Delivery != resource.CatalogRemoved {
		t.Fatalf("catalog of a revoked agent = %+v, %v", after, err)
	}
	if left, err := capabilities.ListUnsettledAgentCommands(ctx, time.Now(), 10); err != nil ||
		slices.ContainsFunc(left, func(c resource.AgentCommand) bool {
			return c.CommandID == late.CommandID || c.CommandID == remove.CommandID
		}) {
		t.Fatalf("a removal was queued for a revoked agent: %+v, %v", left, err)
	}
}
