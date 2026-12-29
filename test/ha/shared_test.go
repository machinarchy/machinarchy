package ha

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// copiedAgent: agent-0 is copied with its state, and the two machines renew at
// different gateways. The server notices it, neither gets work, and the other
// agent hosts go on (ADR-134). It runs last: the identity stays shared.
func copiedAgent(t *testing.T, topo *topology) {
	original := topo.agents[0]
	if err := original.stop(30 * time.Second); err != nil {
		t.Fatalf("stop agent-0: %v", err)
	}
	state := stateFileOf(t, original)
	raw, err := os.ReadFile(state) // #nosec G304 -- the harness's own file
	if err != nil {
		t.Fatal(err)
	}
	copyState := filepath.Join(topo.work, "agent-0-copy", "state.json")
	if err := os.MkdirAll(filepath.Dir(copyState), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyState, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	clone := &process{name: "agent-0-copy", binary: original.binary, dir: original.dir, env: slices.Clone(original.env)}
	setEnv(original, "MACHINARCHY_AGENT_SERVER_URL", "http://"+topo.grpcAddrs[0])
	setEnv(clone, "MACHINARCHY_AGENT_SERVER_URL", "http://"+topo.grpcAddrs[1])
	setEnv(clone, "MACHINARCHY_AGENT_STATE_FILE", copyState)
	original.start(t)
	clone.start(t)
	topo.agents = append(topo.agents, clone)
	began := time.Now()

	waitFor(t, 3*time.Minute, "the copy to be noticed", func() bool {
		var host struct {
			Status struct {
				Conditions []struct {
					Type, Reason string
				} `json:"conditions"`
			} `json:"status"`
		}
		if topo.owner.do(t, http.MethodGet, "/api/v1/managed/hosts/"+topo.agentIDs[0], nil, &host) != http.StatusOK {
			return false
		}
		for _, c := range host.Status.Conditions {
			if c.Type == "Ready" {
				return c.Reason == "AgentOnTwoMachines"
			}
		}
		return false
	})
	t.Logf("two machines noticed %s after both started", time.Since(began).Round(time.Second))

	var refused struct {
		Code string `json:"code"`
	}
	status := topo.owner.do(t, http.MethodPost, "/api/v1/managed/operations",
		map[string]any{"hostIds": topo.agentIDs[:1], "task": map[string]any{"name": "runtime.info", "timeoutSeconds": 20}}, &refused)
	if status != http.StatusConflict || refused.Code != "agent_on_two_machines" {
		t.Fatalf("a run for the copied host = %d %+v", status, refused)
	}
	others := topo.submit(map[string]any{"hostIds": topo.agentIDs[1:], "task": map[string]any{"name": "runtime.info", "timeoutSeconds": 20}})
	if op := topo.waitTerminal(others, 2*time.Minute); op.Status.State != "Succeeded" {
		t.Errorf("the other agent hosts: %s %v", op.Status.State, op.states())
	}
	if !original.alive() || !clone.alive() {
		t.Error("an agent stopped; both go on renewing")
	}
}

// stateFileOf is where an agent of the harness keeps its identity.
func stateFileOf(t *testing.T, p *process) string {
	t.Helper()
	for _, entry := range p.env {
		if value, ok := strings.CutPrefix(entry, "MACHINARCHY_AGENT_STATE_FILE="); ok {
			return value
		}
	}
	t.Fatalf("%s has no state file", p.name)
	return ""
}

func setEnv(p *process, name, value string) {
	p.env = append(slices.DeleteFunc(p.env, func(entry string) bool { return strings.HasPrefix(entry, name+"=") }), name+"="+value)
}
