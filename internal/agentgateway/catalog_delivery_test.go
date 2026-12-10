package agentgateway_test

import (
	"context"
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
	parsed, err := resource.ParseConfigurationDocument([]byte("apiVersion: machinarchy.io/config/v1\nitems:\n  - {id: motd, type: file, spec: {path: /etc/motd, content: x}}\n"))
	if err != nil {
		t.Fatal(err)
	}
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
