package resource

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Host facts are what a host reported about itself. They are observations:
// never desired state, never part of HostSpec, and storing them changes
// neither the Host's generation nor its revision. They are reported by the
// host, so they are untrusted input and bounded here.

const (
	maxFactLength = 256
	maxFactCPUs   = 1 << 20
	// MaxFactClockSkew is how far ahead of this process a collection time may
	// be. A later one is refused: it would hide every newer observation.
	MaxFactClockSkew = 5 * time.Minute
)

// ErrHostFactsNotFound reports a Host with no stored facts.
var ErrHostFactsNotFound = errors.New("host facts not found")

// HostFacts is the latest observation of one Host.
type HostFacts struct {
	WorkspaceID  int       `json:"-"`
	HostID       ID        `json:"-"`
	CollectedAt  time.Time `json:"collectedAt"`
	OSPlatform   string    `json:"osPlatform"`
	OSName       string    `json:"osName,omitempty"`
	OSVersion    string    `json:"osVersion,omitempty"`
	Kernel       string    `json:"kernel,omitempty"`
	Architecture string    `json:"architecture"`
	LogicalCPUs  int       `json:"logicalCpus"`
	// Memory and RootFS are nil when the host cannot report them.
	Memory *Capacity `json:"memory,omitempty"`
	RootFS *Capacity `json:"rootFs,omitempty"`
}

// Capacity is a total and available number of bytes.
type Capacity struct {
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"`
}

// HostFactsRepository persists the latest facts of each Host.
type HostFactsRepository interface {
	// SaveHostFacts stores facts that are newer than the stored ones. Older
	// or repeated facts, and facts of a Host that no longer exists in the
	// workspace, are dropped without an error.
	SaveHostFacts(ctx context.Context, facts HostFacts) error
	// GetHostFacts returns ErrHostFactsNotFound when none are stored.
	GetHostFacts(ctx context.Context, workspaceID int, hostID ID) (*HostFacts, error)
}

// Validate checks facts received at now.
func (f HostFacts) Validate(now time.Time) error {
	if f.WorkspaceID <= 0 || f.HostID.Validate() != nil {
		return fmt.Errorf("%w: facts need a workspace and a Host", ErrInvalidResource)
	}
	// The lower bound also keeps the time representable in nanoseconds.
	if f.CollectedAt.Year() < 2000 || f.CollectedAt.After(now.Add(MaxFactClockSkew)) {
		return fmt.Errorf("%w: facts collection time is missing, too old or in the future", ErrInvalidResource)
	}
	if f.OSPlatform == "" || f.Architecture == "" {
		return fmt.Errorf("%w: facts need an OS platform and an architecture", ErrInvalidResource)
	}
	for _, value := range []string{f.OSPlatform, f.OSName, f.OSVersion, f.Kernel, f.Architecture} {
		if len(value) > maxFactLength || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
			return fmt.Errorf("%w: a fact is too long or has control characters", ErrInvalidResource)
		}
	}
	if f.LogicalCPUs < 1 || f.LogicalCPUs > maxFactCPUs {
		return fmt.Errorf("%w: facts CPU count is out of range", ErrInvalidResource)
	}
	for _, c := range []*Capacity{f.Memory, f.RootFS} {
		if c != nil && (c.TotalBytes > math.MaxInt64 || c.AvailableBytes > c.TotalBytes) {
			return fmt.Errorf("%w: a facts capacity is out of range", ErrInvalidResource)
		}
	}
	return nil
}

// FactsRefreshRepository finds the Hosts whose facts the Control Manager
// should ask for again.
type FactsRefreshRepository interface {
	// ListHostsDueForFacts returns, in (workspace, ID) order after the given
	// key, managed Hosts bound to an unrevoked agent whose facts are missing
	// or collected at or before cutoff. A Host with a refresh that is
	// unfinished or was created after cutoff is left out.
	ListHostsDueForFacts(ctx context.Context, cutoff time.Time, after HostKey, limit int) ([]HostKey, error)
}
