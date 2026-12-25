package commands_test

import (
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// ADR-072 §1: the CLI sends the key, never resends, and says when the server
// did not honor it.
func TestRunIdempotencyKey(t *testing.T) {
	submit := func(fake *runFake, key string) result {
		return runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--idempotency-key", key, "--", "uptime")
	}

	fake := newRunFake(fleet("web", 3, 3)...)
	got := submit(fake, "deploy-1")
	if got.code != 0 || fake.submitCount() != 1 || fake.submits[0].IdempotencyKey != "deploy-1" || strings.Contains(got.stderr, "ignored --idempotency-key") {
		t.Fatalf("honored key = %+v", got)
	}

	old := newRunFake(fleet("web", 3, 3)...)
	old.ignoreKey = true
	if got := submit(old, "deploy-1"); got.code != 0 || !strings.Contains(got.stderr, "the server ignored --idempotency-key") ||
		!strings.Contains(got.stderr, "sending it again would run it again") {
		t.Fatalf("older server = %+v", got)
	}

	reused := newRunFake(fleet("web", 3, 3)...)
	reused.keyReused = true
	if got := submit(reused, "deploy-1"); got.code != clierr.ExitConflict || !strings.Contains(got.stderr, "already used for a different run. Nothing ran") {
		t.Fatalf("reused key = %+v", got)
	}

	for _, bad := range []string{"", "a b", strings.Repeat("k", 129)} {
		fake := newRunFake(fleet("web", 3, 3)...)
		if got := submit(fake, bad); got.code != clierr.ExitUsage || fake.submitCount() != 0 {
			t.Errorf("key %q = %+v", bad, got)
		}
	}
	// Running the failed hosts again takes a key too.
	again := newRunFake(fleet("web", 2, 3)...)
	id := runID("11112222", 1)
	again.put(operation(id, "Failed", target("web-01", "Failed", exit(1), "", ""), target("web-02", "Succeeded", exit(0), "", "")))
	if got := runCLI(t, again, runCfg{}, "run", "r-11112222", "--retry-failed", "--yes", "--idempotency-key", "retry-1"); again.submitCount() != 1 || again.submits[0].IdempotencyKey != "retry-1" {
		t.Errorf("retry with a key = %+v", got)
	}
	if got := runCLI(t, newRunFake(), runCfg{}, "run", "--idempotency-key", "k"); got.code != clierr.ExitUsage {
		t.Errorf("key without a submit = %+v", got)
	}
}
