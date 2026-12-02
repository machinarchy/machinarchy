package operationworker_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func (e *capabilityEnv) submitNamed(capability string, hosts ...*resource.Host) resource.ID {
	e.t.Helper()
	var targets []resource.OperationTargetSpec
	for _, host := range hosts {
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: host.Metadata.Name, AccessProfileID: e.profile.ID, AccessProfileRevision: e.revision.Revision})
	}
	op, err := resource.NewCapabilityOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{Targets: targets,
		Capability: &resource.CapabilitySpec{Name: capability, Input: json.RawMessage(`{}`), TimeoutSeconds: 30}}, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.stores.Operations.CreateOperation(e.ctx, op); err != nil {
		e.t.Fatal(err)
	}
	return op.ID
}

func factsOutput(at time.Time, kernel string) string {
	return fmt.Sprintf(`{"collected_at":%q,"hostname":"web","os":{"platform":"linux","name":"Debian","version":"13","kernel":%q},`+
		`"architecture":"amd64","logical_cpus":4,"memory":{"total_bytes":100,"available_bytes":40},"agent":{"version":"1"}}`,
		at.Format(time.RFC3339Nano), kernel)
}

// run dispatches one capability to one host and returns the published command.
func (e *capabilityEnv) run(capability string, host *resource.Host) (resource.ID, agentv1.Command) {
	e.t.Helper()
	before := len(e.agents.published(agentv1.CommandOperationRequest))
	id := e.submitNamed(capability, host)
	return id, e.waitRequests(before + 1)[before]
}

func TestSystemFactsResultIsStoredOnItsHost(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	host := e.host("web", "agent-web")
	e.start()
	repository := e.stores.Operations.(resource.HostFactsRepository)
	kernel := func() string {
		t.Helper()
		facts, err := repository.GetHostFacts(e.ctx, 1, host.Metadata.ID)
		if errors.Is(err, resource.ErrHostFactsNotFound) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return facts.Kernel
	}
	deliver := func(capability string, status agentv1.OperationStatus, output string) resource.TargetState {
		t.Helper()
		id, cmd := e.run(capability, host)
		if err := e.result(cmd, status, "", output); err != nil {
			t.Fatalf("result not acknowledged: %v", err)
		}
		return target(e.waitTerminal(id), host).State
	}
	now := time.Now()

	// Only a successful system.facts command stores facts.
	deliver(agentv1.CapabilitySystemFacts, agentv1.StatusFailed, factsOutput(now, "failed"))
	deliver("service.status", agentv1.StatusSucceeded, factsOutput(now, "other-capability"))
	// An agent that claims another capability than it was sent stores nothing.
	id, cmd := e.run("service.status", host)
	claimed := cmd
	claimed.Capability = agentv1.CapabilitySystemFacts
	if err := e.result(claimed, agentv1.StatusSucceeded, "", factsOutput(now, "claimed")); err != nil {
		t.Fatal(err)
	}
	e.waitTerminal(id)
	if got := kernel(); got != "" {
		t.Fatalf("facts stored from %q", got)
	}

	id, cmd = e.run(agentv1.CapabilitySystemFacts, host)
	for range 2 { // a redelivered result changes nothing
		if err := e.result(cmd, agentv1.StatusSucceeded, "", factsOutput(now, "6.12")); err != nil {
			t.Fatal(err)
		}
	}
	e.waitTerminal(id)
	facts, err := repository.GetHostFacts(e.ctx, 1, host.Metadata.ID)
	if err != nil || facts.Kernel != "6.12" || facts.OSName != "Debian" || facts.LogicalCPUs != 4 || !facts.CollectedAt.Equal(now) ||
		facts.Memory == nil || facts.Memory.AvailableBytes != 40 || facts.RootFS != nil {
		t.Fatalf("stored facts = %+v, %v", facts, err)
	}

	for name, output := range map[string]string{
		"older":      factsOutput(now.Add(-time.Hour), "older"),
		"future":     factsOutput(now.Add(time.Hour), "future"),
		"too long":   factsOutput(now.Add(time.Second), strings.Repeat("k", 300)),
		"too large":  factsOutput(now.Add(time.Second), strings.Repeat("k", 20<<10)),
		"wrong type": `{"logical_cpus":"many"}`,
		"empty":      `{}`,
	} {
		if state := deliver(agentv1.CapabilitySystemFacts, agentv1.StatusSucceeded, output); state != resource.TargetSucceeded {
			t.Errorf("%s: target = %s, want the result recorded", name, state)
		}
		if got := kernel(); got != "6.12" {
			t.Fatalf("%s: facts overwritten with %q", name, got)
		}
	}

	current, err := e.stores.ResourceHosts.GetHost(e.ctx, 1, host.Metadata.ID)
	if err != nil || current.Metadata.Generation != host.Metadata.Generation {
		t.Fatalf("facts changed the Host generation: %+v, %v", current, err)
	}
}
