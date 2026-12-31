package commands_test

import (
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func TestRunAsksForApprovalByChoice(t *testing.T) {
	for name, args := range map[string][]string{
		"program":    {"--", "uptime"},
		"capability": {"--do", "runtime.info"},
	} {
		fake := approvalFake()
		got := runCLI(t, fake, runCfg{}, append([]string{"run", "--on", "tier=web", "--yes", "--ask-approval"}, args...)...)
		if got.code != clierr.ExitApprovalPending || len(fake.submits) != 1 || !fake.submits[0].AskApproval {
			t.Fatalf("%s: exit %d, sent %+v\n%s", name, got.code, fake.submits, got.stderr)
		}
		if !strings.Contains(got.stderr, "Approval  you ask for it: the run waits until another owner says yes") {
			t.Errorf("%s: the preview does not say it:\n%s", name, got.stderr)
		}
	}
	fake := approvalFake()
	if got := runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "uptime"); fake.submits[0].AskApproval || strings.Contains(got.stderr, "you ask for it") {
		t.Errorf("a run that did not ask: %+v\n%s", fake.submits[0], got.stderr)
	}
}

// A server that does not know the field must not start the run unapproved, and
// its answer is not left as "invalid request".
func TestAskingAnOlderServerForApprovalRunsNothing(t *testing.T) {
	fake := newRunFake(fleet("web", 1, 3)...)
	fake.submitErr = &api.Error{Status: 400, Message: "invalid request"}
	got := runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--ask-approval", "--", "uptime")
	if got.code == 0 || len(fake.submits) != 1 || !strings.Contains(got.stderr, "--ask-approval") || !strings.Contains(got.stderr, "Nothing ran") {
		t.Errorf("exit %d after %d submits:\n%s", got.code, len(fake.submits), got.stderr)
	}
	// One that ignores the field has started it: that is said loudly.
	fake = newRunFake(fleet("web", 1, 3)...)
	got = runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--ask-approval", "--", "uptime")
	if !strings.Contains(got.stderr, "Warning: the server ignored --ask-approval") {
		t.Errorf("no warning:\n%s", got.stderr)
	}
}

func TestAskApprovalIsOnlyForANewRun(t *testing.T) {
	fake := approvalFake()
	for _, args := range [][]string{{"run", "r-9a8b7c6d", "--ask-approval"}, {"run", "r-9a8b7c6d", "--approve", "--ask-approval"}} {
		if got := runCLI(t, fake, runCfg{}, args...); got.code != clierr.ExitUsage {
			t.Errorf("%v: exit = %d\n%s", args, got.code, got.stderr)
		}
	}
}

func TestTheApproverReadsWhyARunWaits(t *testing.T) {
	fake := approvalFake()
	runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "reboot")
	op := fake.scripts[fake.created[0]]
	for i := range op {
		op[i].Spec.ApprovalReasons = []api.ApprovalReason{{Code: "program", Program: "re\x1bboot"}, {Code: "hosts", MoreThan: 2}, {Code: "asked"}, {Code: "later"}}
	}
	if stored, ok := fake.store[fake.created[0]]; ok {
		stored.Spec.ApprovalReasons = []api.ApprovalReason{{Code: "program", Program: "re\x1bboot"}, {Code: "hosts", MoreThan: 2}, {Code: "asked"}, {Code: "later"}}
	}
	for _, args := range [][]string{{"run", "r-9a8b7c6d", "--approve", "--yes"}} {
		got := runCLI(t, fake, runCfg{}, args...)
		for _, want := range []string{"Why it waits: ", "needs approval on this server", "more than 2 hosts", "who started it asked for approval"} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("%v lacks %q:\n%s", args, want, got.stderr)
			}
		}
		if strings.Contains(got.stderr, "\x1b") {
			t.Errorf("unfiltered text: %q", got.stderr)
		}
	}
}
