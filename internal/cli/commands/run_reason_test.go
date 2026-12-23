package commands_test

import (
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func TestRunReason(t *testing.T) {
	server := schedulesServer(t)
	got := scheduleCLI(t, server, "--yes", "--confirm-env", "production", "run", "--on", "tier=web", "--reason", "disk full \u202eelif", "--", "uptime")
	sent := submitted(server)
	if got.code != clierr.ExitApprovalPending || len(sent) != 1 || !strings.Contains(sent[0], `"reason":"disk full `) {
		t.Fatalf("run = %+v, sent %v", got, sent)
	}
	// The preview shows it without the mark that would turn the text around.
	if !strings.Contains(got.stderr, "Reason    disk full") || strings.Contains(got.stderr, "\u202e") {
		t.Errorf("preview: %q", got.stderr)
	}
	// This server answers without it, as an older one would.
	if !strings.Contains(got.stderr, "ignored --reason") {
		t.Errorf("no warning: %q", got.stderr)
	}

	server = schedulesServer(t)
	got = scheduleCLI(t, server, "run", "r-1234abcd", "--reason", "x")
	if got.code != clierr.ExitUsage || len(submitted(server)) != 0 {
		t.Errorf("reason on an existing run = %+v", got)
	}

	server = schedulesServer(t)
	got = scheduleCLI(t, server, "run", "11111111-1111-7111-8111-111111111112")
	if !strings.Contains(got.stderr, "Reason: rotate logs") || strings.Contains(got.stderr+got.stdout, "\x1b") {
		t.Errorf("show = %+v", got)
	}
}
