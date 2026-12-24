package bootstrap

import (
	"net/netip"
	"testing"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// A production server with a stored empty list reaches no public address; a
// development one does.
func TestEmptyAllowListOpensNoPublicAddressInProduction(t *testing.T) {
	public := netip.MustParseAddr("8.8.8.8")
	for _, environment := range []bootconfig.Environment{bootconfig.Development, bootconfig.Production} {
		cfg := testConfig(newDBPath(t))
		cfg.Environment = environment
		runtime, err := Open(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = runtime.Close() })
		policy := runtime.targetPolicyProvider(netpolicy.Default())()
		if err := policy.CheckAddr(public); (err == nil) != (environment == bootconfig.Development) {
			t.Errorf("%v: %v", environment, err)
		}
	}
}
