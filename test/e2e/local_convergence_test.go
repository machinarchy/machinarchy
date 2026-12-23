package e2e

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/service"
)

const localContent = "managed-by-the-agent"

// testLocalConvergence runs agent-local convergence (F4) through a real agent
// on a systemd Host: the agent is told to keep catalogs, an enforce assignment
// opts in, the controller applies it and issues a catalog, and then the agent
// is cut off from the controller. A change made while it is cut off is put back
// by the agent alone, and its run is reported once the connection returns.
func testLocalConvergence(t *testing.T, client *api, agentID string, host rootExecutorHost) {
	t.Helper()
	call := func(method, path string, body any, want int, out any) {
		t.Helper()
		if got := client.do(t, method, "/api/v1/managed/"+path, body, out); got != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, got, want)
		}
	}
	// Other flows have agents of their own, so this one is found by name.
	hostname := host.sh(t, "hostname")
	connected := func() bool {
		var agents agentList
		return client.do(t, http.MethodGet, "/api/v1/agents", nil, &agents) == http.StatusOK &&
			slices.ContainsFunc(agents.Items, func(a agentListItem) bool { return a.Hostname == hostname && a.Connected })
	}
	file := func() string { return host.sh(t, "cat /etc/myapp/local.conf 2>/dev/null || true") }

	host.sh(t, "install -d -m 0755 /etc/myapp; printf '%s\n' 'config.observe file /etc/myapp/' 'config.apply file /etc/myapp/' >>/etc/machinarchy/executor/allow")
	host.sh(t, "echo MACHINARCHY_AGENT_LOCAL_CONVERGENCE_ENABLED=true >>/etc/machinarchy-agent/agent.env; systemctl restart machinarchy-agent")
	waitFor(t, time.Minute, "the agent to reconnect", connected)

	var configuration, assignment struct {
		ID              string
		ResourceVersion uint64
	}
	call("POST", "configurations", map[string]any{"name": "e2e-local", "document": "apiVersion: " + configv1.APIVersion +
		"\nitems:\n  - id: local\n    type: file\n    spec:\n      path: /etc/myapp/local.conf\n      content: " + localContent + "\n"}, 201, &configuration)
	call("POST", "config-assignments", map[string]any{"name": "e2e-local", "configurationId": configuration.ID, "revision": 1,
		"mode": "enforce", "targets": map[string]any{"include": []string{agentID}}, "maxTargets": 1,
		"localConvergence": true, "localIntervalSeconds": 300}, 201, &assignment)

	view := func() (view service.ConfigLocalHostView, ok bool) {
		var drift service.ConfigDriftView
		call("GET", "config-assignments/"+assignment.ID+"/drift", nil, 200, &drift)
		for _, local := range drift.Local {
			if string(local.HostID) == agentID {
				return local, true
			}
		}
		return view, false
	}
	waitFor(t, 6*time.Minute, "the controller to enforce the file", func() bool { return file() == localContent })
	defer func() {
		if t.Failed() {
			t.Logf("agent journal:\n%s", host.sh(t, "journalctl -u machinarchy-agent --no-pager | tail -40"))
			// Signed envelopes and the key seed are long and useless here.
			t.Logf("file: %s\nagent state:\n%s", file(), host.sh(t, `sed -E 's/"(privileged_envelope|envelope|agent_key_seed)": *"[^"]*"/"\1":""/g' /var/lib/machinarchy-agent/state.json | tail -c 6000`))
			t.Logf("root executor journal:\n%s", host.sh(t, "journalctl -u 'machinarchy-executor*' --no-pager | tail -30 | cut -c1-600"))
		}
	}()
	waitFor(t, 6*time.Minute, "the catalog to be installed", func() bool {
		local, ok := view()
		return ok && local.Delivery == "installed"
	})
	if local, _ := view(); local.NotConverging {
		t.Fatalf("the agent refused the catalog: %+v", local)
	}

	// Cut the agent off, and change the file where only the agent can see it.
	// A firewall rule, not a restart: a restarted agent waits for the controller
	// before it starts its dispatcher, so only a running agent shows local convergence.
	const controllerIP = "$(getent ahostsv4 host.docker.internal | awk 'NR==1{print $1}')"
	host.sh(t, "iptables -I OUTPUT -d "+controllerIP+" -p tcp -j REJECT --reject-with tcp-reset; iptables -I INPUT -s "+controllerIP+" -p tcp -j DROP")
	waitFor(t, 2*time.Minute, "the agent to disconnect", func() bool { return !connected() })
	host.sh(t, "echo tampered >/etc/myapp/local.conf")
	waitFor(t, 8*time.Minute, "the agent to restore the file on its own", func() bool { return file() == localContent })
	if connected() {
		t.Fatal("the agent reconnected before the file was restored")
	}

	// The agent reports the run it made while it was offline.
	host.sh(t, "iptables -F OUTPUT; iptables -F INPUT")
	waitFor(t, 3*time.Minute, "the agent to reconnect", connected)
	waitFor(t, 6*time.Minute, "the local run that changed the file to be reported", func() bool {
		local, ok := view()
		return ok && local.LastRunAt != nil && slices.Contains(local.ChangedItems, "local") && !local.CatalogSuspended
	})
}
