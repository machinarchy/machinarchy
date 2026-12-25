package shared

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// The web UI reads the same file (web/src/test/plan-summary.test.tsx).
func TestPlanSummaryMatchesSharedCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/plan-summaries.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Name  string
			Hosts []struct {
				State string
				Items []string
			}
			Line string
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 {
		t.Fatal("no cases in testdata")
	}
	for _, c := range file.Cases {
		var hosts []api.ConfigPlanHost
		for _, h := range c.Hosts {
			host := api.ConfigPlanHost{State: h.State}
			for _, status := range h.Items {
				host.Items = append(host.Items, api.ConfigPlanItem{Status: status})
			}
			hosts = append(hosts, host)
		}
		if got := PlanSummary(hosts); got != c.Line {
			t.Errorf("%s: got %q, want %q", c.Name, got, c.Line)
		}
	}
}
