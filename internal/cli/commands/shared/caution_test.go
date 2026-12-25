package shared

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// The web UI reads the same file (web/src/test/caution.test.tsx), so both say
// the same about a command.
func TestCautionMatchesSharedCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/caution-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases map[string][][]string `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	list := readCautions()
	for kind, commands := range file.Cases {
		for _, argv := range commands {
			got := ""
			if caution := CautionFor(argv); caution != nil {
				got = caution.What
			}
			if want := list.Kinds[kind].What; got != want {
				t.Errorf("%q: got %q, want %q", argv, got, want)
			}
		}
	}

	for kind, text := range list.Kinds {
		if len(file.Cases[kind]) == 0 || strings.Count(text.What, "{hosts}") != 1 || text.Then == "" {
			t.Errorf("%s needs a command in the cases and a text that says where: %+v", kind, text)
		}
	}
	for i, rule := range list.Rules {
		tried := false
		for _, argv := range file.Cases[rule.Kind] {
			argv = list.started(argv)
			tried = tried || rule.fits(argv[0], argv[1:])
		}
		if _, known := list.Kinds[rule.Kind]; !known || !tried {
			t.Errorf("rule %d (%s, %s) has no text or no command in the cases", i+1, rule.Kind, rule.Program.pattern)
		}
	}
}

func TestCautionForRunKnowsTheServiceCapability(t *testing.T) {
	for input, want := range map[string]bool{
		`{"service":"ssh.service","action":"stop"}`:   true,
		`{"service":"nginx.service","action":"stop"}`: false,
		`{"service":7}`: false,
		``:              false,
	} {
		if got := CautionForRun(nil, &api.TaskSpec{Name: "service.control", Input: json.RawMessage(input)}); (got != nil) != want {
			t.Errorf("%s: got %+v", input, got)
		}
	}
	if got := CautionForRun(nil, &api.TaskSpec{Name: "system.facts"}); got != nil {
		t.Errorf("system.facts: got %+v", got)
	}
	if got := CautionForRun(nil, nil); got != nil {
		t.Errorf("nothing to run: got %+v", got)
	}
}
