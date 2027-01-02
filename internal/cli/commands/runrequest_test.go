package commands_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// heldRequest is a run that waits, which its author may not run in production.
func heldRequest(t *testing.T, change func(*api.Operation)) *runFake {
	t.Helper()
	fake := approvalFake()
	runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "echo", "a b")
	op := fake.store[fake.created[0]]
	op.Requested = true
	op.Spec.ApprovalReasons = []api.ApprovalReason{{Code: "role", Environments: []string{"produ\x1bction", "staging"}}, {Code: "asked"}}
	if change != nil {
		change(op)
	}

	return fake
}

// The approval sends the environments that the owner was shown, and the line is
// there with --quiet too.
func TestTheApproverIsToldWhereTheAuthorMayNotRun(t *testing.T) {
	const line = "Why it waits: who asked may not run commands in production, staging"
	for name, args := range map[string][]string{"plain": nil, "quiet": {"-q"}} {
		fake := heldRequest(t, func(op *api.Operation) { op.Spec.ApprovalReasons[0].Environments[0] = "production" })
		got := runCLI(t, fake, runCfg{}, append(args, "run", "r-9a8b7c6d", "--approve", "--yes")...)
		if got.code != 0 || !strings.Contains(got.stderr, line) || !slices.Equal(fake.roleMissingIn, []string{"production", "staging"}) {
			t.Errorf("%s: exit %d, sent %q\n%s", name, got.code, fake.roleMissingIn, got.stderr)
		}
	}
	// A name is sent as the server wrote it and printed clean.
	fake := heldRequest(t, nil)
	if got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--approve", "--yes"); strings.Contains(got.stderr, "\x1b") || fake.roleMissingIn[0] != "produ\x1bction" {
		t.Errorf("sent %q\n%q", fake.roleMissingIn, got.stderr)
	}
	// Without the reason nothing is sent.
	fake = heldRequest(t, func(op *api.Operation) { op.Spec.ApprovalReasons = []api.ApprovalReason{{Code: "asked"}} })
	if got := runCLI(t, fake, runCfg{}, "-q", "run", "r-9a8b7c6d", "--approve", "--yes"); got.code != 0 || fake.roleMissingIn != nil || strings.Contains(got.stderr, "may not run") {
		t.Errorf("exit %d, sent %q\n%s", got.code, fake.roleMissingIn, got.stderr)
	}
}

func TestTheApproverReadsTheWholeCommand(t *testing.T) {
	fake := heldRequest(t, nil)
	if got := runCLI(t, fake, runCfg{}, "--dry-run", "run", "r-9a8b7c6d", "--approve"); !strings.Contains(got.stderr, "echo 'a b'") || strings.Contains(got.stderr, "nobody sees") {
		t.Errorf("a plain command:\n%s", got.stderr)
	}
	fake = heldRequest(t, func(op *api.Operation) {
		op.Spec.Work = api.ProgramWork(api.RunSpec{Argv: []string{"echo", "a\u202eb"}, Concurrency: 1})
		op.Spec.Reason = "no\u200bthing"
	})
	got := runCLI(t, fake, runCfg{}, "--dry-run", "run", "r-9a8b7c6d", "--approve")
	for _, want := range []string{"Careful: this command has characters that nobody sees (1)", "Careful: this reason has characters that nobody sees (1)"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("no %q:\n%s", want, got.stderr)
		}
	}
}

// Whoever asked is told what they will see, before and after.
func TestWhoeverAsksIsToldWhatTheySee(t *testing.T) {
	const note = "You see whether it worked, not what it printed."
	fake := approvalFake()
	fake.requested = true
	got := runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--ask-approval", "--", "uptime")
	if got.code != clierr.ExitApprovalPending || !strings.Contains(got.stderr, note) {
		t.Errorf("exit %d\n%s", got.code, got.stderr)
	}
	if got := runCLI(t, approvalFake(), runCfg{}, "run", "--on", "tier=web", "--yes", "--ask-approval", "--", "uptime"); strings.Contains(got.stderr, note) {
		t.Errorf("an operator who asks by choice is told it:\n%s", got.stderr)
	}
}

// After the end the missing output is explained, also when a host failed. With
// output in the answer there is nothing to explain.
func TestARequestWithoutOutputSaysWhy(t *testing.T) {
	const note = "Whoever asked for this run sees whether it worked, not what it printed."
	for name, output := range map[string]string{"hidden": "", "shown": "up 3 days"} {
		fake := heldRequest(t, func(op *api.Operation) {
			op.Status.State = "Failed"
			for i := range op.Status.Targets {
				exit := 1
				op.Status.Targets[i].State, op.Status.Targets[i].Result = "Failed", &api.TargetResult{ExitCode: &exit, Stdout: output}
			}
		})
		if got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d"); strings.Contains(got.stderr, note) != (output == "") {
			t.Errorf("%s: exit %d\n%s", name, got.code, got.stderr)
		}
	}
}

// A new try is a new request: the flag goes with it.
func TestARetryCanAskForApproval(t *testing.T) {
	fake := heldRequest(t, func(op *api.Operation) {
		op.Status.State, op.Status.Targets[0].State = "Failed", "Failed"
	})
	runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--retry-failed", "--ask-approval", "--reason", "again", "--yes")
	if sent := fake.submits[len(fake.submits)-1]; !sent.AskApproval || sent.Reason != "again" || sent.RetryOf == "" {
		t.Errorf("sent %+v", sent)
	}
}
