package hostaccess

import (
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A check that reuses a recent scan did not look now, and says when it did.
func TestAReusedScanSaysWhenItWasMade(t *testing.T) {
	older, newer := time.Now().Add(-5*time.Minute), time.Now().Add(-4*time.Minute)
	keys := []resource.ObservedHostKey{{LastSeenAt: newer}, {LastSeenAt: older}}
	for _, step := range scannedSteps("HostKeyPendingApproval", keys, false) {
		if step.LastKnownAt != nil {
			t.Errorf("a new scan: %s has %v", step.Name, step.LastKnownAt)
		}
	}
	for _, step := range scannedSteps("HostKeyPendingApproval", keys, true) {
		seen := step.State != resource.CheckStepNotChecked
		if seen != (step.LastKnownAt != nil) || (seen && !step.LastKnownAt.Equal(older)) {
			t.Errorf("a reused scan: %s %s has %v", step.Name, step.State, step.LastKnownAt)
		}
	}
}
