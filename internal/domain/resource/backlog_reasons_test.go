package resource_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// The metric that the alert reads counts as unreachable what the CLI and the
// web UI call "cannot connect": the three are tested against one file.
func TestHostCountsAgreeWithWhatPeopleSee(t *testing.T) {
	raw, err := os.ReadFile("../../cli/commands/shared/testdata/host-reasons.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Reasons map[string]struct{ CLI string } `json:"reasons"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for reason, want := range file.Reasons {
		state := resource.HostCountState(resource.HostActive, resource.ConditionFalse, reason)
		if (state == resource.HostCountUnreachable) != (want.CLI == "cannot connect") {
			t.Errorf("%s: counted as %q, shown as %q", reason, state, want.CLI)
		}
	}
}
