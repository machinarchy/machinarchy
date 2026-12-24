package agentgateway

import (
	"testing"
	"time"
)

func TestPausesGrowToTheLimitAndStartAgainForAnotherCommand(t *testing.T) {
	var p pauses
	now := time.Now()
	for _, want := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		if got := p.failed("a", "cmd-1", time.Time{}, now); got != want*time.Second {
			t.Fatalf("pause = %s, want %s", got, want*time.Second)
		}
		if got := p.remaining("a", now); got != want*time.Second {
			t.Fatalf("remaining = %s, want %s", got, want*time.Second)
		}
		now = now.Add(want * time.Second)
		if got := p.remaining("a", now); got != 0 {
			t.Fatalf("remaining after the pause = %s", got)
		}
	}
	if got := p.failed("a", "cmd-2", time.Time{}, now); got != firstPrepareRetry {
		t.Fatalf("pause of another command = %s, want %s", got, firstPrepareRetry)
	}
	p.settled("a", "cmd-1") // a cancel sent meanwhile must not end it
	if got := p.remaining("a", now); got != firstPrepareRetry {
		t.Fatalf("remaining after another command was sent = %s", got)
	}
	p.settled("a", "cmd-2")
	if got := p.remaining("a", now); got != 0 {
		t.Fatalf("remaining after a send = %s", got)
	}
}

// The commands behind one that expires do not wait for its next try.
func TestAPauseEndsWhenItsCommandExpires(t *testing.T) {
	var p pauses
	now := time.Now()
	if got := p.failed("a", "cmd-1", now.Add(300*time.Millisecond), now); got != 300*time.Millisecond {
		t.Fatalf("pause = %s, want 300ms", got)
	}
	if got := p.failed("a", "cmd-1", now.Add(-time.Second), now); got != 0 {
		t.Fatalf("pause of an expired command = %s, want 0", got)
	}
}

func TestPausesOfAgentsThatWentAwayAreForgotten(t *testing.T) {
	var p pauses
	now := time.Now()
	p.failed("gone", "cmd-1", time.Time{}, now)
	p.failed("waits", "cmd-2", time.Time{}, now.Add(maxPrepareRetry))
	p.forget(now.Add(maxPrepareRetry + 2*firstPrepareRetry))
	if _, ok := p.agents["gone"]; ok || len(p.agents) != 1 {
		t.Fatalf("pauses = %v, want only the agent that still waits", p.agents)
	}
}
