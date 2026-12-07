package agent

import "testing"

func TestForwardsPrivileged(t *testing.T) {
	for version, want := range map[string]bool{
		"0.3.0": false, "v0.3.9": false, "v0.1.0": false,
		"0.4.0": true, "v0.4.1": true, "v0.10.0": true, "1.0.0": true,
		"": true, "dev": true,
	} {
		if got := forwardsPrivileged(version); got != want {
			t.Errorf("%q: %v, want %v", version, got, want)
		}
	}
}
