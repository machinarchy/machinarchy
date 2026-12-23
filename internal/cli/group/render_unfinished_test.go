package group

import (
	"bytes"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// A run that is still going must not be headlined as failed: hosts that have
// not finished are neither succeeded nor failed.
func TestHeadlineOfAnUnfinishedRun(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		states []string
		want   string
	}{
		"not started":  {[]string{StatePending}, "0 of 1 hosts succeeded, 0 did not, 1 not finished"},
		"running":      {[]string{StateSucceeded, StateRunning}, "1 of 2 hosts succeeded, 0 did not, 1 not finished"},
		"some failed":  {[]string{StateFailed, StatePending, StateRunning}, "0 of 3 hosts succeeded, 1 did not, 2 not finished"},
		"all finished": {[]string{StateFailed}, "1 of 1 hosts failed"},
	} {
		results := make([]Result, len(tt.states))
		for i, state := range tt.states {
			results[i] = Result{Host: "web-0" + string(rune('1'+i)), State: state}
		}
		var out bytes.Buffer
		if err := RenderPerHost(&out, results, RenderOptions{Style: ui.Style{Plain: true}, Width: 80, RunID: "r-4c2d9e10"}); err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(out.String(), "\n")
		if !strings.HasSuffix(first, tt.want) {
			t.Errorf("%s: first line %q, want it to end with %q", name, first, tt.want)
		}
		if name != "all finished" && strings.Contains(out.String(), "--retry-failed") {
			t.Errorf("%s: suggests a retry while the run is going:\n%s", name, out.String())
		}
	}
}
