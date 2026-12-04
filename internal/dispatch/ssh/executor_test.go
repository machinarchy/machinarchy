package ssh

import (
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestAttachedOutputMasksAndTrimsTheCut(t *testing.T) {
	const secret = "ssh-test-password"
	m := resource.NewOutputMasker([][]byte{[]byte(secret)})
	stars := strings.Repeat("*", len(secret))
	whole := &agentv1.ExecStream{Size: int64(len("out " + secret)), Data: []byte("out " + secret)}
	if got := attachedOutput(m, whole); got != "out "+stars {
		t.Fatalf("whole stream = %q", got)
	}
	// Both sides of the cut hold a partial value that no match can find.
	head, tail := secret+" and then ssh-test-passw", "word and finally "+secret
	got := attachedOutput(m, &agentv1.ExecStream{Size: 1000, Data: []byte(head), Tail: []byte(tail), Dropped: 1000 - int64(len(head)+len(tail))})
	if !strings.HasPrefix(got, stars) || !strings.HasSuffix(got, stars) || !strings.Contains(got, "bytes omitted") ||
		strings.Contains(got, "ssh-") || strings.Contains(got, "word") {
		t.Fatalf("cut stream = %q", got)
	}
	long := resource.NewOutputMasker([][]byte{[]byte(strings.Repeat("x", resource.MaxMaskedFormBytes+1))})
	if !long.Withholds() || attachedOutput(long, whole) != withheldNotice || attachedOutput(long, &agentv1.ExecStream{}) != "" {
		t.Fatal("a value too long to mask must withhold output")
	}
	if attachedOutput(m, nil) != "" {
		t.Fatal("no stream")
	}
}
