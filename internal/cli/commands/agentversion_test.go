package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

func agentVersionServer(t *testing.T, agents string, status int) *apiServer {
	t.Helper()
	hosts := hostJSON("h1", "web-01", 1, "prof-2", "Active", "True", "Ready", `{}`) + "," +
		hostJSON("h3", "db-01", 1, "prof-1", "Active", "True", "Ready", `{}`)
	routes := map[string]string{
		"GET /api/v1/environments":                   `[{"id":1,"name":"production"}]`,
		"GET /api/v1/managed/hosts":                  `{"items":[` + hosts + `]}`,
		"GET /api/v1/managed/hosts/h3":               hostJSON("h3", "db-01", 1, "prof-1", "Active", "True", "Ready", `{}`),
		"GET /api/v1/managed/operations":             `{"items":[]}`,
		"GET /api/v1/managed/access-profiles/prof-1": `{"id":"prof-1","name":"agents","spec":{"connectorKind":"agent"}}`,
		"GET /api/v1/managed/access-profiles/prof-2": `{"id":"prof-2","name":"deploy","spec":{"connectorKind":"ssh"}}`,
	}
	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/agents" {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(agents))
			return
		}
		body, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	})
}

const oldAgent = `{"items":[{"id":"gone","hostId":"h3","agentVersion":"v0.1.0","revokedAt":"2026-12-01T00:00:00Z"},` +
	`{"id":"a1","hostId":"h3","agentVersion":"v0.14.0","availableVersion":"0.15.0"}]}`

const updateCommand = "releases/download/v0.15.0/install.sh && sudo bash install.sh"

func TestHostsNameTheAgentVersionAndTheNewerOne(t *testing.T) {
	server := agentVersionServer(t, oldAgent, http.StatusOK)
	config := writeConfig(t, server.URL, "tok")

	list := execute(t, nil, "", "--config", config, "hosts")
	if list.code != 0 || !strings.Contains(list.stdout, "AGENT") || !strings.Contains(list.stdout, "0.14.0 (0.15.0 is available)") ||
		!strings.Contains(list.stderr, updateCommand) || strings.Contains(list.stdout, "0.1.0 ") {
		t.Fatalf("hosts = %+v", list)
	}
	show := execute(t, nil, "", "--config", config, "hosts", "show", "db-01")
	if show.code != 0 || !strings.Contains(show.stdout, "Agent:         0.14.0 (0.15.0 is available)") || !strings.Contains(show.stdout, updateCommand) {
		t.Fatalf("show = %+v", show)
	}
	asJSON := execute(t, nil, "", "--config", config, "hosts", "show", "db-01", "-o", "json")
	if asJSON.code != 0 || !strings.Contains(asJSON.stdout, `"availableVersion": "0.15.0"`) {
		t.Fatalf("show -o json = %+v", asJSON)
	}
}

func TestHostsSayOnlyTheVersionOfACurrentAgent(t *testing.T) {
	server := agentVersionServer(t, `{"items":[{"id":"a1","hostId":"h3","agentVersion":"v0.15.0"}]}`, http.StatusOK)
	config := writeConfig(t, server.URL, "tok")

	list := execute(t, nil, "", "--config", config, "hosts")
	if list.code != 0 || !strings.Contains(list.stdout, "0.15.0") || strings.Contains(list.stdout+list.stderr, "available") ||
		strings.Contains(list.stderr, "install.sh") {
		t.Fatalf("hosts = %+v", list)
	}
}

func TestHostsStillListWhenTheAgentsCannotBeRead(t *testing.T) {
	server := agentVersionServer(t, `{"error":"no","code":"forbidden"}`, http.StatusForbidden)
	config := writeConfig(t, server.URL, "tok")

	list := execute(t, nil, "", "--config", config, "hosts")
	if list.code != 0 || !strings.Contains(list.stdout, "db-01") {
		t.Fatalf("hosts = %+v", list)
	}
	show := execute(t, nil, "", "--config", config, "hosts", "show", "db-01")
	if show.code != 0 || !strings.Contains(show.stdout, "Agent:         could not be read") {
		t.Fatalf("show = %+v", show)
	}
}

func TestHostsWithoutAnAgentDoNotAskForAgents(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")

	show := execute(t, nil, "", "--config", config, "hosts", "show", "web-01")
	if show.code != 0 || strings.Contains(show.stdout, "Agent:") || server.countOf("GET", "/api/v1/agents") != 0 {
		t.Fatalf("show = %+v", show)
	}
}
