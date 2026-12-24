package commands_test

import (
	"strings"
	"testing"
)

// A host allows a configuration task per item, so its name alone would allow
// nothing. It is refused before the server is asked for anything.
func TestHostsPrepareRefusesConfigurationTasks(t *testing.T) {
	server := configsServer(t)
	config := writeConfig(t, server.URL, "tok")
	for _, allow := range []string{"config.apply", "executor.probe,config.observe", "config.apply file /etc/myapp/"} {
		got := execute(t, nil, "", "--config", config, "hosts", "prepare", "web-01", "--access", "sudo-admin", "--allow", allow)
		if got.code != 2 || !strings.Contains(got.stderr, "for each item") || !strings.Contains(got.stderr, "machinarchy assignments allow-list") {
			t.Errorf("--allow %q = %+v", allow, got)
		}
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.requests) != 0 {
		t.Errorf("%d requests were sent", len(server.requests))
	}
}
