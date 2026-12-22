package shared

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// The web UI reads the same file (web/src/test/app.test.tsx), so both name a
// host alike.
func TestHostReadinessMatchesSharedReasons(t *testing.T) {
	raw, err := os.ReadFile("testdata/host-reasons.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Reasons map[string]struct{ CLI string } `json:"reasons"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Reasons) == 0 {
		t.Fatal("no reasons in testdata")
	}
	for reason, want := range file.Reasons {
		host := api.Host{}
		host.Status.Conditions = []api.Condition{{Type: "Ready", Status: "False", Reason: reason}}
		if got, _ := HostReadiness(host); got != want.CLI {
			t.Errorf("%s: got %q, want %q", reason, got, want.CLI)
		}
	}
}
