package resource

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Host facts are what a host reported about itself. They are observations:
// never desired state, never part of HostSpec, and storing them changes
// neither the Host's generation nor its revision. They are reported by the
// host, so they are untrusted input and bounded here.

const (
	maxFactLength = 256
	maxFactCPUs   = 1 << 20
	// The list bounds are those of protocol v0.1.1.
	maxFactDisks      = 16
	maxFactInterfaces = 16
	maxFactAddresses  = 8 // per interface
	// MaxFactClockSkew is how far ahead of this process a collection time may
	// be. A later one is refused: it would hide every newer observation.
	MaxFactClockSkew = 5 * time.Minute
)

var customFactKey = regexp.MustCompile(`^[a-z0-9]([a-z0-9_.-]*[a-z0-9])?$`)

// ValidCustomFactKey reports whether key can name a custom fact (ADR-070).
func ValidCustomFactKey(key string) bool {
	return len(key) <= agentv1.MaxCustomFactKey && customFactKey.MatchString(key)
}

// ValidCustomFactValue reports whether value can be a custom fact's value.
func ValidCustomFactValue(value string) bool {
	return value != "" && len(value) <= agentv1.MaxCustomFactValue && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, unicode.IsControl)
}

// ErrHostFactsNotFound reports a Host with no stored facts.
var ErrHostFactsNotFound = errors.New("host facts not found")

// HostFacts is the latest observation of one Host.
type HostFacts struct {
	WorkspaceID  domain.WorkspaceID `json:"-"`
	HostID       ID                 `json:"-"`
	CollectedAt  time.Time          `json:"collectedAt"`
	OSPlatform   string             `json:"osPlatform"`
	OSName       string             `json:"osName,omitempty"`
	OSVersion    string             `json:"osVersion,omitempty"`
	Kernel       string             `json:"kernel,omitempty"`
	Architecture string             `json:"architecture"`
	LogicalCPUs  int                `json:"logicalCpus"`
	// Memory and RootFS are nil when the host cannot report them.
	Memory *Capacity `json:"memory,omitempty"`
	RootFS *Capacity `json:"rootFs,omitempty"`
	// Disks and Interfaces are empty when the host does not report them (an
	// older agent, a container or a system other than Linux).
	Disks      []Disk             `json:"disks,omitempty"`
	Interfaces []NetworkInterface `json:"interfaces,omitempty"`
	// Custom are the operator's static facts. CustomTruncated reports that
	// some of the Host's custom input was left out.
	Custom          map[string]string `json:"custom,omitempty"`
	CustomTruncated bool              `json:"customTruncated,omitempty"`
}

// Disk is one mounted filesystem.
type Disk struct {
	Mount          string `json:"mount"`
	Device         string `json:"device,omitempty"`
	Filesystem     string `json:"filesystem,omitempty"`
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"`
}

// NetworkInterface is one network interface. Addresses are in CIDR form.
type NetworkInterface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac,omitempty"`
	Up        bool     `json:"up"`
	Addresses []string `json:"addresses,omitempty"`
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
	GetHostFacts(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID) (*HostFacts, error)
	// ListHostFacts returns the stored facts of the named Hosts, at most
	// MaxPageSize of them. Hosts without facts are absent from the result.
	ListHostFacts(ctx context.Context, workspaceID domain.WorkspaceID, hostIDs []ID) (map[ID]*HostFacts, error)
}

// Validate checks facts received at now.
//
//nolint:gocognit // predates the limit; split when next reworked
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
	if len(f.Disks) > maxFactDisks || len(f.Interfaces) > maxFactInterfaces {
		return fmt.Errorf("%w: facts list too many disks or interfaces", ErrInvalidResource)
	}
	if len(f.Custom) > agentv1.MaxCustomFacts {
		return fmt.Errorf("%w: facts list too many custom facts", ErrInvalidResource)
	}
	for key, value := range f.Custom {
		if !ValidCustomFactKey(key) || !ValidCustomFactValue(value) {
			return fmt.Errorf("%w: a custom fact has an invalid key or value", ErrInvalidResource)
		}
	}
	values := []string{f.OSPlatform, f.OSName, f.OSVersion, f.Kernel, f.Architecture}
	capacities := []*Capacity{f.Memory, f.RootFS}
	for _, d := range f.Disks {
		if d.Mount == "" {
			return fmt.Errorf("%w: a facts disk needs a mount point", ErrInvalidResource)
		}
		values = append(values, d.Mount, d.Device, d.Filesystem)
		capacities = append(capacities, &Capacity{TotalBytes: d.TotalBytes, AvailableBytes: d.AvailableBytes})
	}
	for _, i := range f.Interfaces {
		if i.Name == "" || len(i.Addresses) > maxFactAddresses {
			return fmt.Errorf("%w: a facts interface needs a name and a bounded address list", ErrInvalidResource)
		}
		values = append(values, i.Name, i.MAC)
		values = append(values, i.Addresses...)
	}
	for _, value := range values {
		if len(value) > maxFactLength || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
			return fmt.Errorf("%w: a fact is too long or has control characters", ErrInvalidResource)
		}
	}
	if f.LogicalCPUs < 1 || f.LogicalCPUs > maxFactCPUs {
		return fmt.Errorf("%w: facts CPU count is out of range", ErrInvalidResource)
	}
	for _, c := range capacities {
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
	// key, managed Hosts with an Access Profile whose facts are missing or
	// collected at or before cutoff. Hosts bound to no unrevoked agent are
	// included only with unbound (the SSH Hosts are among them). A Host with
	// a refresh that is unfinished or was created after cutoff is left out.
	ListHostsDueForFacts(ctx context.Context, cutoff time.Time, unbound bool, after HostKey, limit int) ([]FactsDueHost, error)
}

// FactsDueHost is a Host whose facts are due.
type FactsDueHost struct {
	HostKey
	// AgentBound says an unrevoked agent is bound to the Host.
	AgentBound bool
}
