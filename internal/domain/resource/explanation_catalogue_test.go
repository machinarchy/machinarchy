package resource

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var updateRunbook = flag.Bool("update", false, "rewrite the table of error codes in docs/operator/runbook.md")

const runbookFile = "../../../docs/operator/runbook.md"

// stringConstants returns the string constants of the files whose name
// matches, by constant name.
func stringConstants(t *testing.T, pattern string, name *regexp.Regexp) map[string]string {
	t.Helper()
	files, err := filepath.Glob(pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("no files for %s: %v", pattern, err)
	}
	found := map[string]string{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			spec, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, value := range spec.Values {
				literal, ok := value.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING || !name.MatchString(spec.Names[i].Name) {
					continue
				}
				text, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				found[spec.Names[i].Name] = text
			}
			return true
		})
	}
	return found
}

func hasExplanation(class string) bool {
	_, own := errorExplanations[ErrorClass(class)]
	_, same := launchClasses[ErrorClass(class)]
	return own || same
}

// A new error class, or a new code in the agent protocol, needs words.
func TestEveryErrorCodeIsExplained(t *testing.T) {
	classes := stringConstants(t, "*.go", regexp.MustCompile(`^ErrorClass`))
	if len(classes) < 60 {
		t.Fatalf("only %d error classes found; the search is broken", len(classes))
	}
	for name, class := range classes {
		if !hasExplanation(class) {
			t.Errorf("%s (%s) has no entry in explanation_catalogue.go", name, class)
		}
	}

	out, err := exec.Command("go", "list", "-f", "{{.Dir}}", "github.com/machinarchy/machinarchy-agent/protocol/agentv1").Output()
	if err != nil {
		t.Fatalf("find the agent protocol: %v", err)
	}
	protocol := filepath.Join(strings.TrimSpace(string(out)), "*.go")
	refusals := stringConstants(t, protocol, regexp.MustCompile(`^Refusal`))
	codes := stringConstants(t, protocol, regexp.MustCompile(`^Code[A-Z]`))
	if len(refusals) < 10 || len(codes) < 10 {
		t.Fatalf("%d refusals and %d codes found; the search is broken", len(refusals), len(codes))
	}
	for name, code := range refusals {
		// An SSH run adds the prefix (refusalClass); a privileged task does not.
		for _, class := range []string{"executor_" + code, code} {
			if !hasExplanation(class) {
				t.Errorf("%s (%s) has no entry in explanation_catalogue.go", name, class)
			}
		}
	}
	for name, code := range codes {
		if !hasExplanation(code) {
			t.Errorf("%s (%s) has no entry in explanation_catalogue.go", name, code)
		}
	}
}

func TestExplanationsAreComplete(t *testing.T) {
	check := func(code string, e Explanation, ran bool) {
		if e.Summary == "" || e.Why == "" || e.Next == "" || !strings.HasPrefix(e.Command, "machinarchy ") {
			t.Errorf("%s: a part is missing: %+v", code, e)
		}
		if (e.Ran != "") != ran {
			t.Errorf("%s: ran = %q", code, e.Ran)
		}
		if e.Ran == RanUnknown && !strings.Contains(strings.ToLower(e.Next), "look at the host") && code != string(ErrorClassPrepareFailed) {
			t.Errorf("%s may have run, so the next step is to look at the host: %q", code, e.Next)
		}
		if e.Ran == RanUnknown && strings.Contains(e.Command, "--retry") {
			t.Errorf("%s may have run, so its command must not run it again", code)
		}
	}
	for class, e := range errorExplanations {
		check(string(class), e, true)
	}
	for reason, e := range hostExplanations {
		check(reason, e, false)
	}
	for at, e := range checkStepExplanations {
		check(string(at.step)+" "+at.reason, e, false)
		if _, ok := hostExplanations[at.reason]; !ok || !slices.Contains(sshCheckSteps, at.step) {
			t.Errorf("%v is no reason of a step", at)
		}
	}
	for class, same := range launchClasses {
		if _, ok := errorExplanations[same]; !ok {
			t.Errorf("%s points at %s, which has no entry", class, same)
		}
	}
}

// The classes the runbook calls uncertain. Saying "no" for one of them would
// make people run a command twice.
func TestUncertainClassesNeverClaimAnything(t *testing.T) {
	for _, class := range []ErrorClass{ErrorClassWorkerStopped, ErrorClassDispatchLost, ErrorClassWorkerPanic, ErrorClassSupervisorLost,
		ErrorClassUnreachable, ErrorClassUnreachableDuringCancel, ErrorClassStateMissing, ErrorClassRemoteExecutionFailed,
		ErrorClassOutcomeUnknown, ErrorClassTimeout, ErrorClassCancelled, ErrorClassNoResult, ErrorClassAssignmentSuperseded, "privileged_reply_lost", ErrorClassAllowListChangedLate} {
		if got := ExplainErrorClass(class).Ran; got != RanUnknown {
			t.Errorf("%s: ran = %q, want unknown", class, got)
		}
	}
}

func TestHostExplainedSaysAReasonOnceAndKeepsTheOriginal(t *testing.T) {
	host := &Host{Metadata: HostMetadata{Name: "my web"}, Status: HostStatus{Conditions: []Condition{
		{Type: "Ready", Status: ConditionFalse, Reason: "ConnectionRefused"},
		{Type: "Reachable", Status: ConditionFalse, Reason: "ConnectionRefused"},
		{Type: "Configured", Status: ConditionTrue, Reason: "ConfigurationPresent"},
		{Type: "Other", Status: ConditionFalse, Reason: "NewReason"},
	}}}
	got := host.Explained().Status.Conditions
	if e := got[0].Explanation; e == nil || e.Command != "machinarchy hosts check 'my web'" {
		t.Fatalf("explanation = %+v", e)
	}
	for _, c := range got[1:] {
		if c.Explanation != nil {
			t.Errorf("%s was explained: %+v", c.Type, c.Explanation)
		}
	}
	if host.Status.Conditions[0].Explanation != nil {
		t.Fatal("the original changed: an explanation could be stored")
	}
}

const (
	tableStart = "<!-- Generated from internal/domain/resource/explanation_catalogue.go by `go test ./internal/domain/resource -run TestRunbook -update`. Do not edit. -->\n"
	tableEnd   = "<!-- End of the generated table. -->\n"
)

func runbookTable() string {
	var b strings.Builder
	b.WriteString("| Error class | Did it run? | What happened | Next step |\n|---|---|---|---|\n")
	classes := slices.Collect(maps.Keys(errorExplanations))
	classes = slices.AppendSeq(classes, maps.Keys(launchClasses))
	slices.Sort(classes)
	for _, class := range classes {
		e := ExplainErrorClass(class)
		fmt.Fprintf(&b, "| `%s` | %s | %s %s | %s |\n", class, e.Ran, e.Summary, e.Why, e.Next)
	}
	return b.String()
}

// The runbook's table is generated, and every code its other tables name is in
// the catalogue.
func TestRunbookMatchesTheCatalogue(t *testing.T) {
	data, err := os.ReadFile(runbookFile)
	if err != nil {
		t.Fatal(err)
	}
	before, rest, started := strings.Cut(string(data), tableStart)
	table, after, ended := strings.Cut(rest, tableEnd)
	if !started || !ended {
		t.Fatal("the marks of the generated table are gone from the runbook")
	}
	if *updateRunbook {
		if err := os.WriteFile(runbookFile, []byte(before+tableStart+runbookTable()+tableEnd+after), 0o600); err != nil {
			t.Fatal(err)
		}
	} else if table != runbookTable() {
		t.Error("the runbook's error table is out of date: run `go test ./internal/domain/resource -run TestRunbook -update`")
	}

	code := regexp.MustCompile("`([a-z]+(?:_[a-z]+)*)`")
	inTable, checked := false, 0
	for _, line := range strings.Split(before+after, "\n") {
		switch {
		case strings.HasPrefix(line, "| Error class |"):
			inTable = true
		case !strings.HasPrefix(line, "|"):
			inTable = false
		case inTable:
			for _, m := range code.FindAllStringSubmatch(strings.SplitN(line, "|", 3)[1], -1) {
				checked++
				if !hasExplanation(m[1]) {
					t.Errorf("the runbook names %s, which has no entry in the catalogue", m[1])
				}
			}
		}
	}
	if checked < 30 {
		t.Errorf("only %d codes found in the runbook's tables; the search is broken", checked)
	}
}
