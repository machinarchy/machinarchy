package commands_test

import (
	"strings"
	"testing"
)

const unusedAgents = `[{"id":"agent-a","hostname":"web-old","unused":true,"lastSeenAt":"2026-11-01T10:00:00Z"},` +
	`{"id":"agent-b","hostname":"dev-box"},` +
	`{"id":"agent-c","hostname":"db-gone","unused":true,"connected":true},` +
	`{"id":"agent-d","hostname":"web-01","hostId":"h7"}]`

// An identity is revoked by its ID alone, also when its host is gone, and
// typing the ID confirms it.
func TestHostsRevokeAgentByIDWithoutAHost(t *testing.T) {
	server := revokeByNameServer(t, `[]`, unusedAgents)
	if got := agentRun(t, server, false, "", "hosts", "revoke-agent", "--agent-id", "agent-a", "--no-input", "--yes"); got.code == 0 ||
		server.countOf("POST", "/api/v1/agents/agent-a/revoke") != 0 {
		t.Fatalf("--yes must not be enough: %+v", got)
	}
	got := agentRun(t, server, false, "", "hosts", "revoke-agent", "--agent-id", "agent-a", "--no-input", "--confirm", "agent-a")
	if got.code != 0 || server.countOf("POST", "/api/v1/agents/agent-a/revoke") != 1 || server.countOf("GET", "/api/v1/managed/hosts") != 0 {
		t.Fatalf("revoke by ID = %+v", got)
	}
}

// --unused shows what it would revoke first, and only what the server says has
// no host: a development agent of the shared token is not in it.
func TestHostsRevokeUnusedAgents(t *testing.T) {
	server := revokeByNameServer(t, `[]`, unusedAgents)
	got := agentRun(t, server, false, "", "hosts", "revoke-agent", "--unused", "--no-input")
	if got.code != 2 || !strings.Contains(got.stderr+got.stdout, "agent-a") || !strings.Contains(got.stderr+got.stdout, "db-gone") {
		t.Fatalf("without a confirmation it must list and stop: %+v", got)
	}
	if server.countOf("POST", "/api/v1/agents/agent-a/revoke") != 0 {
		t.Fatal("revoked without a confirmation")
	}
	got = agentRun(t, server, false, "", "hosts", "revoke-agent", "--unused", "--no-input", "--yes")
	if got.code != 0 || server.countOf("POST", "/api/v1/agents/agent-a/revoke") != 1 || server.countOf("POST", "/api/v1/agents/agent-c/revoke") != 1 ||
		server.countOf("POST", "/api/v1/agents/agent-b/revoke") != 0 || server.countOf("POST", "/api/v1/agents/agent-d/revoke") != 0 {
		t.Fatalf("revoke the unused = %+v", got)
	}

	// A server that does not say which are unused gets nothing revoked.
	old := revokeByNameServer(t, `[]`, `[{"id":"agent-a"},{"id":"agent-d","hostId":"h7"}]`)
	got = agentRun(t, old, false, "", "hosts", "revoke-agent", "--unused", "--no-input", "--yes")
	if got.code != 0 || old.countOf("POST", "/api/v1/agents/agent-a/revoke") != 0 {
		t.Fatalf("an older server = %+v", got)
	}
}

func TestHostsRevokeAgentTakesOneWayOfSayingWhich(t *testing.T) {
	server := revokeByNameServer(t, `[]`, unusedAgents)
	for _, args := range [][]string{
		{"hosts", "revoke-agent"},
		{"hosts", "revoke-agent", "web-01", "--unused"},
		{"hosts", "revoke-agent", "--unused", "--agent-id", "agent-a"},
	} {
		if got := agentRun(t, server, false, "", append(args, "--no-input", "--yes")...); got.code != 2 {
			t.Errorf("%v exit = %d", args, got.code)
		}
	}
}
