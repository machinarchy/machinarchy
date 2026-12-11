package resource

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// MaxFactHistoryPerHost bounds the stored changes of one Host's facts. Adding
// one more drops the oldest.
const MaxFactHistoryPerHost = 100

// HostFactsHistoryRepository reads and prunes the changes of Hosts' facts.
// Entries are written by whatever stores the latest facts.
type HostFactsHistoryRepository interface {
	// ListHostFactsHistory returns the facts of one Host as they were first
	// seen after each change, newest first.
	ListHostFactsHistory(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID) ([]HostFacts, error)
	// PruneHostFactsHistory removes at most limit entries collected before
	// cutoff, in every workspace, and returns how many. The newest entry of a
	// Host is kept whatever its age.
	PruneHostFactsHistory(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

// Fingerprint identifies what facts say about a Host, to tell a change from a
// new observation of the same state. It ignores the collection time, the
// available bytes (they differ at nearly every collection) and list order.
func (f HostFacts) Fingerprint() (string, error) {
	f.CollectedAt = time.Time{}
	total := func(c *Capacity) *Capacity {
		if c == nil {
			return nil
		}
		return &Capacity{TotalBytes: c.TotalBytes}
	}
	f.Memory, f.RootFS = total(f.Memory), total(f.RootFS)

	f.Disks = slices.Clone(f.Disks)
	for i := range f.Disks {
		f.Disks[i].AvailableBytes = 0
	}
	slices.SortFunc(f.Disks, func(a, b Disk) int {
		return cmp.Or(cmp.Compare(a.Mount, b.Mount), cmp.Compare(a.Device, b.Device))
	})
	f.Interfaces = slices.Clone(f.Interfaces)
	for i := range f.Interfaces {
		f.Interfaces[i].Addresses = slices.Sorted(slices.Values(f.Interfaces[i].Addresses))
	}
	slices.SortFunc(f.Interfaces, func(a, b NetworkInterface) int { return cmp.Compare(a.Name, b.Name) })

	encoded, err := json.Marshal(f)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
