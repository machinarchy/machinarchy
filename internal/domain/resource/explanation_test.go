package resource

import (
	"strings"
	"testing"
)

func failedRun(class ErrorClass, host string, attempts int) *Operation {
	return &Operation{ID: "1a2b3c4d-0000-4000-8000-000000000000", Status: OperationStatus{Targets: []OperationTarget{
		{Spec: OperationTargetSpec{DisplayName: host}, State: TargetFailed, Attempts: attempts, Result: &TargetResult{ErrorClass: class}},
		{Spec: OperationTargetSpec{DisplayName: "fine"}, State: TargetSucceeded, Result: &TargetResult{}},
	}}}
}

func TestExplainedNamesTheHostAndKeepsTheOriginal(t *testing.T) {
	op := failedRun(ErrorClassConnectionRefused, "web-01", 0)
	got := op.Explained().Status.Targets
	if e := got[0].Result.Explanation; e == nil || e.Ran != RanNo || e.Command != "machinarchy hosts check web-01" {
		t.Fatalf("explanation = %+v", e)
	}
	if got[1].Result.Explanation != nil {
		t.Fatal("a target without an error class was explained")
	}
	if op.Status.Targets[0].Result.Explanation != nil {
		t.Fatal("the original changed: an explanation could be stored")
	}
	if e := failedRun(ErrorClassTimeout, "web-01", 0).Explained().Status.Targets[0].Result.Explanation; e.Command != "machinarchy run r-1a2b3c4d --host web-01" {
		t.Fatalf("command = %q", e.Command)
	}
	if (*Operation)(nil).Explained() != nil {
		t.Fatal("nil must stay nil")
	}
}

// The result is the last attempt's, so "it did not run" says nothing about the
// attempts before.
func TestExplainedDoesNotPromiseAnythingForEarlierAttempts(t *testing.T) {
	e := failedRun(ErrorClassConnectionRefused, "web-01", 2).Explained().Status.Targets[0].Result.Explanation
	if e.Ran != RanUnknown || !strings.Contains(e.Why, "earlier") {
		t.Fatalf("explanation = %+v", e)
	}
}

func TestExplainErrorClassAnswersForAnUnknownCode(t *testing.T) {
	if e := ExplainErrorClass("from_a_newer_agent"); e.Summary == "" || e.Next == "" || e.Ran != RanUnknown {
		t.Fatalf("explanation = %+v", e)
	}
}

func TestExplanationCommandQuotesNames(t *testing.T) {
	for name, want := range map[string]string{
		"web-01": "web-01", "db.example:22": "db.example:22", "": "''", "my web": "'my web'",
		"a;reboot": "'a;reboot'", "$(id)": "'$(id)'", "it's": `'it'\''s'`, "{run}": "'{run}'",
	} {
		if got := (Explanation{Command: "x {host}"}).fill(name, "abc").Command; got != "x "+want {
			t.Errorf("%q: %q, want %q", name, got, "x "+want)
		}
	}
}
