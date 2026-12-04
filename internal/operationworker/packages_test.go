package operationworker_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// largestPackages is a system.packages output as near the protocol's output
// bound as whole packages get.
func largestPackages(t *testing.T, at time.Time) (string, int) {
	t.Helper()
	list := agentv1.SystemPackages{CollectedAt: at, Manager: agentv1.PackageManagerDpkg, Truncated: true}
	for i := 0; ; i++ {
		list.Packages = append(list.Packages, agentv1.Package{Name: fmt.Sprintf("package-%05d", i), Version: "1:2.3.4-5+deb13u1", Architecture: "amd64"})
		encoded, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) > agentv1.MaxPackagesOutput {
			list.Packages = list.Packages[:i]
			encoded, err = json.Marshal(list)
			if err != nil {
				t.Fatal(err)
			}
			return string(encoded), i
		}
	}
}

func TestSystemPackagesResultIsStoredOnItsHost(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	host := e.host("web", "agent-web")
	e.start()
	repository := e.stores.Operations.(resource.HostPackagesRepository)
	deliver := func(capability string, status agentv1.OperationStatus, output string) {
		t.Helper()
		id, cmd := e.run(capability, host)
		if err := e.result(cmd, status, "", output); err != nil {
			t.Fatalf("result not acknowledged: %v", err)
		}
		e.waitTerminal(id)
	}
	absent := func(step string) {
		t.Helper()
		if _, err := repository.GetHostPackages(e.ctx, 1, host.Metadata.ID); !errors.Is(err, resource.ErrHostPackagesNotFound) {
			t.Fatalf("%s: an inventory was stored: %v", step, err)
		}
	}
	at := time.Now().Add(-time.Minute)
	output, count := largestPackages(t, at)

	deliver(agentv1.CapabilitySystemPackages, agentv1.StatusFailed, output)
	absent("failed collection")
	deliver("service.status", agentv1.StatusSucceeded, output)
	absent("another capability")
	deliver(agentv1.CapabilitySystemPackages, agentv1.StatusSucceeded, `{"collected_at":"2026-01-01T00:00:00Z","manager":"dpkg","packages":[]}`)
	absent("empty list")

	id, cmd := e.run(agentv1.CapabilitySystemPackages, host)
	if err := e.result(cmd, agentv1.StatusSucceeded, "", output); err != nil {
		t.Fatal(err)
	}
	// The run keeps only the start of the output; the inventory is whole.
	if stored := target(e.waitTerminal(id), host); stored.State != resource.TargetSucceeded {
		t.Fatalf("target = %s", stored.State)
	}
	expect := func(step string) {
		t.Helper()
		got, err := repository.GetHostPackages(e.ctx, 1, host.Metadata.ID)
		if err != nil || len(got.Packages) != count || !got.Truncated || got.Manager != "dpkg" || !got.CollectedAt.Equal(at) {
			t.Fatalf("%s: inventory = %v", step, err)
		}
	}
	expect("stored")

	now := time.Now().UTC().Format(time.RFC3339Nano)
	newer := func(manager, packages string) string {
		return fmt.Sprintf(`{"collected_at":%q,"manager":%q,"packages":%s}`, now, manager, packages)
	}
	for name, hostile := range map[string]string{
		"empty":     newer("dpkg", `[]`),
		"manager":   newer("brew", `[{"name":"a","version":"1"}]`),
		"control":   newer("dpkg", `[{"name":"a\u001b[31m","version":"1"}]`),
		"long":      newer("dpkg", fmt.Sprintf(`[{"name":%q,"version":"1"}]`, make([]byte, 200))),
		"wrong":     `{"packages":"all"}`,
		"too large": output + string(make([]byte, 100)),
	} {
		deliver(agentv1.CapabilitySystemPackages, agentv1.StatusSucceeded, hostile)
		expect(name)
	}
}

func TestPackagesRefreshOperationRunsAndStoresTheInventory(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	host := e.host("web", "agent-web")
	refresher, err := controlmanager.NewFactsRefresher(controlmanager.FactsRefresherDependencies{
		Due: dueHosts{{HostKey: resource.HostKey{WorkspaceID: 1, ID: host.Metadata.ID}, AgentBound: true}}, Hosts: e.stores.ResourceHosts, Profiles: e.stores.ResourceProfiles,
		Operations: e.stores.Operations, Logger: testLogger(), Agents: true, Packages: true}, 6*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	e.start()
	if _, err := refresher.Reconcile(e.ctx, controlmanager.ResourceKey{Kind: refresher.Kind(), WorkspaceID: 1, ID: "hosts"}); err != nil {
		t.Fatal(err)
	}
	cmd := e.waitRequests(1)[0]
	if cmd.Capability != agentv1.CapabilitySystemPackages {
		t.Fatalf("capability = %s", cmd.Capability)
	}
	output, count := largestPackages(t, time.Now())
	if err := e.result(cmd, agentv1.StatusSucceeded, "", output); err != nil {
		t.Fatal(err)
	}
	inventories := e.stores.Operations.(resource.HostPackagesRepository)
	e.waitFor("stored inventory", func() bool {
		stored, err := inventories.GetHostPackages(e.ctx, 1, host.Metadata.ID)
		return err == nil && len(stored.Packages) == count
	})
	events, err := e.stores.Audit.ListAuditEvents(e.ctx, 1, domain.AuditFilter{Action: domain.AuditOperationCreated, Limit: 10})
	if err != nil || len(events) != 1 || events[0].ActorUserID != 0 || events[0].Source != "packages-refresh" {
		t.Fatalf("audit events = %+v, %v", events, err)
	}
}
