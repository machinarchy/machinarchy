package commands_test

import (
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// machinarchy run ID says what ran, who asked, and who decided.
func TestRunShowSaysWhoAskedAndWhoDecided(t *testing.T) {
	at := time.Date(2026, 12, 30, 9, 15, 0, 0, time.UTC)
	for decision, label := range map[string]string{"approved": "Approved by: bob", "rejected": "Rejected by: bob", "confirmed": "Confirmed by: bob"} {
		fake := newRunFake(fleet("web", 1, 0)...)
		fake.members = []api.Member{{ID: 1, Username: "alice"}, {ID: 2, Username: "bob"}}
		id := runID("4b2d9e10", 1)
		op := operation(id, "Succeeded", target("web-01", "Succeeded", exit(0), "ok\n", ""))
		op.CreatedBy = &api.OperationActor{UserID: 1}
		op.Status.Approval = &api.OperationApproval{Decision: decision, DecidedByUserID: 2, DecidedAt: &at}
		fake.put(op)

		got := runCLI(t, fake, runCfg{}, "run", "r-4b2d9e10")
		for _, want := range []string{"Command: systemctl is-active nginx", "Asked by: alice", label + ", 2026-12-"} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("%s: no %q in %+v", decision, want, got)
			}
		}
		asJSON := runCLI(t, fake, runCfg{}, "run", "r-4b2d9e10", "-o", "json")
		for _, want := range []string{`"createdByName": "alice"`, `"command": [`, `"decidedByName": "bob"`, `"userId": 1`, `"decidedByUserId": 2`} {
			if !strings.Contains(asJSON.stdout, want) {
				t.Errorf("%s: no %s in %s", decision, want, asJSON.stdout)
			}
		}
		if quietJSON := runCLI(t, fake, runCfg{}, "run", "r-4b2d9e10", "-q", "-o", "json"); quietJSON.stdout != asJSON.stdout {
			t.Errorf("%s: -q changes the JSON: %s", decision, quietJSON.stdout)
		}
		quiet := runCLI(t, fake, runCfg{}, "run", "r-4b2d9e10", "-q")
		if strings.Contains(quiet.stderr+quiet.stdout, "alice") || strings.Contains(quiet.stderr+quiet.stdout, "Command:") {
			t.Errorf("%s: -q = %+v", decision, quiet)
		}
	}

	// Who may not list members gets numbers, and no name in the JSON; a
	// command that the server hid stays hidden.
	fake := newRunFake(fleet("web", 1, 0)...)
	op := operation(runID("4b2d9e10", 1), "Succeeded", target("web-01", "Succeeded", exit(0), "", ""))
	op.Spec.Work = api.ProgramWork(api.RunSpec{})
	op.CreatedBy = &api.OperationActor{UserID: 7, APITokenID: 3}
	fake.put(op)
	got := runCLI(t, fake, runCfg{}, "run", "r-4b2d9e10")
	if !strings.Contains(got.stderr, "Asked by: user 7 with API token 3") || strings.Contains(got.stderr, "Command:") {
		t.Errorf("unnamed = %+v", got)
	}
	if asJSON := runCLI(t, fake, runCfg{}, "run", "r-4b2d9e10", "-o", "json"); strings.Contains(asJSON.stdout, "createdByName") {
		t.Errorf("unnamed JSON = %s", asJSON.stdout)
	}
}
