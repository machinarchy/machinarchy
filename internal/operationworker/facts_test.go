package operationworker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/domain"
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
		`"architecture":"amd64","logical_cpus":4,"custom":{"role":"web"},"custom_truncated":true,"memory":{"total_bytes":100,"available_bytes":40},"agent":{"version":"1"},`+
		`"disks":[{"mount":"/data","device":"/dev/sdb1","filesystem":"xfs","total_bytes":50,"available_bytes":20}],`+
		`"interfaces":[{"name":"eth0","mac":"02:00:00:00:00:01","up":true,"addresses":["10.0.0.5/24"]}]}`,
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

	if !reflect.DeepEqual(facts.Disks, []resource.Disk{{Mount: "/data", Device: "/dev/sdb1", Filesystem: "xfs", TotalBytes: 50, AvailableBytes: 20}}) ||
		!reflect.DeepEqual(facts.Interfaces, []resource.NetworkInterface{{Name: "eth0", MAC: "02:00:00:00:00:01", Up: true, Addresses: []string{"10.0.0.5/24"}}}) {
		t.Fatalf("stored disks and interfaces = %+v, %+v", facts.Disks, facts.Interfaces)
	}
	if !reflect.DeepEqual(facts.Custom, map[string]string{"role": "web"}) || !facts.CustomTruncated {
		t.Fatalf("stored custom facts = %q, truncated %v", facts.Custom, facts.CustomTruncated)
	}
	custom := func(custom string) string {
		return strings.Replace(factsOutput(now.Add(time.Second), "hostile"), `{"role":"web"}`, custom, 1)
	}

	for name, output := range map[string]string{
		"older":          factsOutput(now.Add(-time.Hour), "older"),
		"future":         factsOutput(now.Add(time.Hour), "future"),
		"too long":       factsOutput(now.Add(time.Second), strings.Repeat("k", 300)),
		"too large":      factsOutput(now.Add(time.Second), strings.Repeat("k", 20<<10)),
		"wrong type":     `{"logical_cpus":"many"}`,
		"empty":          `{}`,
		"custom key":     custom(`{"Bad key":"v"}`),
		"custom value":   custom(`{"role":"a\u001b[31m"}`),
		"custom long":    custom(`{"role":"` + strings.Repeat("v", 129) + `"}`),
		"custom nonText": custom(`{"role":1}`),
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

// dueHosts stands in for the store's list of Hosts whose facts are stale.
type dueHosts []resource.FactsDueHost

func (d dueHosts) ListHostsDueForFacts(context.Context, time.Time, bool, resource.HostKey, int) ([]resource.FactsDueHost, error) {
	return d, nil
}

// The fact refresh creates an Operation with no creator, with execution
// settings having no say: the worker runs it, the facts are stored and its
// creation is audited.
func TestFactsRefreshOperationRunsAndStoresFacts(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	host := e.host("web", "agent-web")
	refresher, err := controlmanager.NewFactsRefresher(controlmanager.FactsRefresherDependencies{
		Due: dueHosts{{HostKey: resource.HostKey{WorkspaceID: 1, ID: host.Metadata.ID}, AgentBound: true}}, Hosts: e.stores.ResourceHosts, Profiles: e.stores.ResourceProfiles,
		Operations: e.stores.Operations, Logger: testLogger(), Agents: true}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	e.start()
	if _, err := refresher.Reconcile(e.ctx, controlmanager.ResourceKey{Kind: refresher.Kind(), WorkspaceID: 1, ID: "hosts"}); err != nil {
		t.Fatal(err)
	}
	cmd := e.waitRequests(1)[0]
	if err := e.result(cmd, agentv1.StatusSucceeded, "", factsOutput(time.Now(), "6.12")); err != nil {
		t.Fatal(err)
	}
	facts := e.stores.Operations.(resource.HostFactsRepository)
	e.waitFor("stored facts", func() bool {
		stored, err := facts.GetHostFacts(e.ctx, 1, host.Metadata.ID)
		return err == nil && stored.Kernel == "6.12"
	})
	events, err := e.stores.Audit.ListAuditEvents(e.ctx, 1, domain.AuditFilter{Action: domain.AuditOperationCreated, Limit: 10})
	if err != nil || len(events) != 1 || events[0].ActorUserID != 0 || events[0].Source != "facts-refresh" {
		t.Fatalf("audit events = %+v, %v", events, err)
	}
	if op := e.waitTerminal(resource.ID(events[0].TargetID)); op.Status.State != resource.OperationSucceeded || op.CreatedBy != (resource.ActorRef{}) {
		t.Fatalf("operation = %s by %+v", op.Status.State, op.CreatedBy)
	}
}
