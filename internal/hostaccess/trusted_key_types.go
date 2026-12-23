package hostaccess

import (
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// trustedKeyTypes returns the key types known to belong to the Host's trusted
// keys. Trust holds fingerprints only; the last scan gives their types.
//
// When a trusted key changes, the scan that follows no longer shows it, so its
// type would be forgotten and the Host accepted by its next trusted key, with
// the change never answered. So when a trusted key is missing from the scan, a
// key that was first seen later than the others counts as its replacement, and
// its type stays one of a trusted key until an owner replaces the trust.
func trustedKeyTypes(host *resource.Host) []string {
	observed := host.Status.ObservedHostKeys
	if len(observed) == 0 {
		return nil
	}
	trust := host.Spec.AccessTarget.Trust
	missing := slices.ContainsFunc(trust, func(fingerprint string) bool {
		return !slices.ContainsFunc(observed, func(key resource.ObservedHostKey) bool { return key.Fingerprint == fingerprint })
	})
	oldest := observed[0].FirstSeenAt
	for _, key := range observed {
		if key.FirstSeenAt.Before(oldest) {
			oldest = key.FirstSeenAt
		}
	}
	var types []string
	for _, key := range observed {
		if slices.Contains(trust, key.Fingerprint) || missing && key.FirstSeenAt.After(oldest) {
			types = append(types, key.Algorithm)
		}
	}
	return types
}
