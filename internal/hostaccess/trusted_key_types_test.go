package hostaccess

import (
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestTrustedKeyTypes(t *testing.T) {
	enrolled := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	later := enrolled.Add(24 * time.Hour)
	key := func(algorithm, fingerprint string, seen time.Time) resource.ObservedHostKey {
		return resource.ObservedHostKey{Algorithm: algorithm, Fingerprint: fingerprint, FirstSeenAt: seen}
	}
	ed, ecdsa, rsa := key("ssh-ed25519", "ed", enrolled), key("ecdsa-sha2-nistp256", "ecdsa", enrolled), key("ssh-rsa", "rsa", enrolled)
	for name, tc := range map[string]struct {
		trust    []string
		observed []resource.ObservedHostKey
		want     []string
	}{
		"never scanned":              {[]string{"ed"}, nil, nil},
		"one key of three trusted":   {[]string{"ecdsa"}, []resource.ObservedHostKey{ed, ecdsa, rsa}, []string{"ecdsa-sha2-nistp256"}},
		"a trusted key not seen yet": {[]string{"ecdsa", "next"}, []resource.ObservedHostKey{ed, ecdsa, rsa}, []string{"ecdsa-sha2-nistp256"}},
		"a changed key keeps its type": {[]string{"ed", "ecdsa"},
			[]resource.ObservedHostKey{key("ssh-ed25519", "new", later), ecdsa, rsa}, []string{"ssh-ed25519", "ecdsa-sha2-nistp256"}},
		"a key added to a server whose trusted keys are all there": {[]string{"ecdsa"},
			[]resource.ObservedHostKey{key("ssh-ed25519", "new", later), ecdsa}, []string{"ecdsa-sha2-nistp256"}},
	} {
		t.Run(name, func(t *testing.T) {
			host := &resource.Host{}
			host.Spec.AccessTarget.Trust, host.Status.ObservedHostKeys = tc.trust, tc.observed
			if got := trustedKeyTypes(host); !slices.Equal(got, tc.want) {
				t.Fatalf("types = %v, want %v", got, tc.want)
			}
		})
	}
}
