package commands_test

import (
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func approvalFake() *runFake {
	fake := newRunFake(fleet("web", 3, 3)...)
	fake.needsApproval = true

	return fake
}

func TestRunHeldForApprovalExitsWithoutWatching(t *testing.T) {
	fake := approvalFake()
	got := runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "systemctl", "stop", "nginx")
	if got.code != clierr.ExitApprovalPending {
		t.Fatalf("exit = %d, want %d:\n%s\n%s", got.code, clierr.ExitApprovalPending, got.stdout, got.stderr)
	}
	for _, want := range []string{"waits for approval", "has not started", "machinarchy run r-9a8b7c6d --approve", "cancelled at " + local("2026-12-01T12:00:00Z")} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
		}
	}
	if got.stdout != "" {
		t.Errorf("stdout = %q, want nothing", got.stdout)
	}
	if fake.polls[fake.created[0]] != 0 {
		t.Errorf("the CLI polled a run that is waiting %d times", fake.polls[fake.created[0]])
	}
}

func TestQuietRunHeldForApprovalPrintsTheID(t *testing.T) {
	got := runCLI(t, approvalFake(), runCfg{}, "-q", "run", "--on", "tier=web", "--yes", "--", "uptime")
	if got.code != clierr.ExitApprovalPending || strings.TrimSpace(got.stdout) != runID("9a8b7c6d", 1) {
		t.Fatalf("exit %d stdout %q stderr %q", got.code, got.stdout, got.stderr)
	}
}

func TestApproveAndRejectDecideAPendingRun(t *testing.T) {
	for verb, want := range map[string]struct{ call, text string }{
		"--approve": {"approve", "Approved run r-9a8b7c6d"},
		"--reject":  {"reject", "Rejected run r-9a8b7c6d"},
	} {
		fake := approvalFake()
		runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "systemctl", "stop", "nginx")
		got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", verb, "--yes")
		if got.code != 0 || !strings.Contains(got.stderr, want.text) {
			t.Fatalf("%s: exit %d\n%s\n%s", verb, got.code, got.stdout, got.stderr)
		}
		if len(fake.decisions) != 1 || fake.decisions[0] != want.call+" "+runID("9a8b7c6d", 1) {
			t.Fatalf("%s: decisions = %v", verb, fake.decisions)
		}
		// What is being decided is shown first: the command and the hosts.
		for _, shown := range []string{"systemctl stop nginx", "Hosts (3)"} {
			if !strings.Contains(got.stderr, shown) {
				t.Errorf("%s: stderr lacks %q:\n%s", verb, shown, got.stderr)
			}
		}
	}
}

// The only owner uses the same command, and is told what is recorded.
func TestAConfirmedRunIsNotCalledApproved(t *testing.T) {
	fake := approvalFake()
	fake.confirmNote = "confirmed by the only owner, who also asked for it"
	runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "uptime")
	got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--approve", "--yes")
	if got.code != 0 || !strings.Contains(got.stderr, "Run r-9a8b7c6d: "+fake.confirmNote) || strings.Contains(got.stderr, "Approved") {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
}

func TestDecisionNeedsConfirmationAndAPendingRun(t *testing.T) {
	fake := approvalFake()
	runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "uptime")
	// No terminal and no --yes: nothing is decided.
	if got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--approve"); got.code == 0 || len(fake.decisions) != 0 {
		t.Fatalf("approved without confirmation: exit %d decisions %v", got.code, fake.decisions)
	}
	// A run that is not waiting is refused before anything is sent.
	fake.put(operation(runID("55555555", 5), "Succeeded", target("web-01", "Succeeded", exit(0), "ok\n", "")))
	got := runCLI(t, fake, runCfg{}, "run", "r-55555555", "--approve", "--yes")
	if got.code != clierr.ExitConflict || !strings.Contains(got.stderr, "not waiting for approval") || len(fake.decisions) != 0 {
		t.Fatalf("approve of a finished run: exit %d decisions %v\n%s", got.code, fake.decisions, got.stderr)
	}
}

func TestServerRefusalOfADecisionIsReported(t *testing.T) {
	fake := approvalFake()
	runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "uptime")
	fake.decideErr = &api.Error{Status: 403, Message: "the person who started a run cannot decide its approval"}
	got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--approve", "--yes")
	if got.code != clierr.ExitAuth || !strings.Contains(got.stderr, "Error: approve run r-9a8b7c6d: ") || !strings.Contains(got.stderr, "cannot decide its approval") {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
}

func TestApproveFlagsAreExclusive(t *testing.T) {
	fake := approvalFake()
	for name, args := range map[string][]string{
		"both":        {"run", "r-9a8b7c6d", "--approve", "--reject"},
		"no run":      {"run", "--approve"},
		"with cancel": {"run", "r-9a8b7c6d", "--approve", "--cancel"},
		"with export": {"run", "r-9a8b7c6d", "--reject", "--export", "x.json"},
		"with --on":   {"run", "--on", "all", "--approve", "--", "uptime"},
	} {
		if got := runCLI(t, fake, runCfg{}, args...); got.code != clierr.ExitUsage {
			t.Errorf("%s: exit = %d, want %d\n%s", name, got.code, clierr.ExitUsage, got.stderr)
		}
	}
}

func TestHeldCapabilityRunShowsItsInputToTheApprover(t *testing.T) {
	fake := approvalFake()
	held := runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--do", "service.control", "service=nginx.service", "action=stop")
	if held.code != clierr.ExitApprovalPending {
		t.Fatalf("exit = %d, want %d:\n%s", held.code, clierr.ExitApprovalPending, held.stderr)
	}
	got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--approve", "--yes")
	for _, want := range []string{"capability service.control", "Input: ", "nginx.service", "stop"} {
		if got.code != 0 || !strings.Contains(got.stderr, want) {
			t.Fatalf("exit %d, stderr lacks %q:\n%s", got.code, want, got.stderr)
		}
	}
}

func TestHeldRunTellsTheApproverWhatCannotBeUndone(t *testing.T) {
	fake := approvalFake()
	if held := runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--do", "service.control", "service=ssh.service", "action=stop"); held.code != clierr.ExitApprovalPending {
		t.Fatalf("exit = %d, want %d:\n%s", held.code, clierr.ExitApprovalPending, held.stderr)
	}
	got := runCLI(t, fake, runCfg{}, "run", "r-9a8b7c6d", "--approve", "--yes")
	if got.code != 0 || !strings.Contains(got.stderr, "Careful: This can cut the connection to ") {
		t.Fatalf("exit %d:\n%s", got.code, got.stderr)
	}
}

func TestHeldRunTellsTheOnlyOwnerToConfirmIt(t *testing.T) {
	const note = "You are the only owner, so nobody else can approve it. The same command confirms it"
	one := []api.Member{{ID: 1, Username: "ann", Role: "owner"}, {ID: 2, Username: "bob", Role: "operator"}}
	two := append([]api.Member{{ID: 3, Username: "cy", Role: "owner"}}, one...)
	for name, tc := range map[string]struct {
		members []api.Member
		warns   bool
	}{"one owner": {one, true}, "two owners": {two, false}, "members not listable": {nil, false}} {
		t.Run(name, func(t *testing.T) {
			fake := approvalFake()
			fake.members = tc.members
			got := runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "--", "uptime")
			if got.code != clierr.ExitApprovalPending {
				t.Fatalf("exit = %d:\n%s", got.code, got.stderr)
			}
			if has := strings.Contains(got.stderr, note); has != tc.warns {
				t.Errorf("warning present = %v, want %v:\n%s", has, tc.warns, got.stderr)
			}
		})
	}
}

// A run that somebody rejected, or that nobody decided in time, did not fail
// and was not stopped: nothing ran.
func TestARunThatWasNotApprovedIsNotShownAsFailed(t *testing.T) {
	for decision, want := range map[string]struct{ list, one string }{
		"rejected": {"rejected", "Rejected: nothing ran."},
		"expired":  {"not decided in time", "Nobody decided in time: nothing ran."},
	} {
		fake := newRunFake(fleet("web", 2, 3)...)
		op := operation(runID("9b58bff4", 1), "Cancelled", target("web-01", "Cancelled", nil, "", ""), target("web-02", "Cancelled", nil, "", ""))
		op.Status.Approval = &api.OperationApproval{Decision: decision}
		fake.put(op)

		list := runCLI(t, fake, runCfg{}, "run")
		if list.code != 0 || !strings.Contains(list.stdout, want.list) || strings.Contains(list.stdout, "FAILED") || strings.Contains(strings.ToLower(list.stdout), "cancelled") {
			t.Errorf("%s: list = %+v", decision, list)
		}
		for _, args := range [][]string{{"run", "r-9b58bff4"}, {"run", "r-9b58bff4", "--no-groups"}} {
			one := runCLI(t, fake, runCfg{}, args...)
			if one.code != clierr.ExitAllFailed || !strings.Contains(one.stdout, want.one) || strings.Contains(one.stdout, "failed") || strings.Contains(one.stdout+one.stderr, "--retry-failed") {
				t.Errorf("%s: %v = %+v", decision, args, one)
			}
		}
	}
}

// An approved run that was cancelled later is a cancelled run.
func TestAnApprovedRunKeepsItsResult(t *testing.T) {
	fake := newRunFake(fleet("web", 1, 3)...)
	op := operation(runID("9b58bff4", 1), "Cancelled", target("web-01", "Cancelled", nil, "", ""))
	op.Status.Approval = &api.OperationApproval{Decision: "approved"}
	fake.put(op)
	if got := runCLI(t, fake, runCfg{}, "run"); !strings.Contains(got.stdout, "1 cancelled") {
		t.Errorf("list = %q", got.stdout)
	}
}
