package shared

import (
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// PlanSummary is the first line of a plan: its items by what was found, and on
// how many hosts. The web UI says the same (web/src/components/PlanSummary.tsx);
// testdata/plan-summaries.json holds both to it. An item counts as right only
// when its host was observed and the server said compliant.
func PlanSummary(hosts []api.ConfigPlanHost) string {
	if len(hosts) == 0 {
		return "No hosts in this plan."
	}
	var change, right, failed, unchecked, silent int
	for _, host := range hosts {
		observed := host.State == PlanHostObserved
		if !observed || len(host.Items) == 0 {
			silent++
		}
		for _, item := range host.Items {
			switch {
			case !observed, item.Status == ItemNotRun, item.Status == ItemSkipped, item.Status == ItemUnknown:
				unchecked++
			case item.Status == ItemDrifted:
				change++
			case item.Status == ItemCompliant:
				right++
			default:
				failed++
			}
		}
	}
	noResult := "No result from " + countHosts(silent) + "."
	if change+right+failed+unchecked == 0 {
		return noResult
	}
	parts := []string{fmt.Sprintf("%d to change", change), fmt.Sprintf("%d already right", right)}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	if unchecked > 0 {
		parts = append(parts, fmt.Sprintf("%d not checked", unchecked))
	}
	line := strings.Join(parts, " · ") + ", on " + countHosts(len(hosts)) + "."
	if silent > 0 {
		line += " " + noResult
	}

	return line
}

func countHosts(n int) string {
	if n == 1 {
		return "1 host"
	}

	return fmt.Sprintf("%d hosts", n)
}
