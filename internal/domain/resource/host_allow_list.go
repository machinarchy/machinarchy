package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// HostAllowList is the last allow list seen on one Host (ADR-133 §8). It only
// helps to show what is left to do: the Host decides what is allowed, and
// nothing is allowed or skipped because of this record.
type HostAllowList struct {
	WorkspaceID    domain.WorkspaceID
	HostID         ID
	HostGeneration uint64
	// Service says the root service was installed.
	Service bool
	// Lines are those that allow something. Comments are not kept.
	Lines  []string
	SeenAt time.Time
}

// NewHostAllowList records what file allows. A line that no database keeps is
// left out; it can match none that an assignment needs.
func NewHostAllowList(workspaceID domain.WorkspaceID, hostID ID, generation uint64, service bool, file string, seenAt time.Time) HostAllowList {
	parsed := ParseAllowFile(file)
	lines := slices.DeleteFunc(append(parsed.ByHand(), parsed.Ours()...), func(line string) bool {
		return !utf8.ValidString(line) || strings.ContainsRune(line, 0)
	})
	return HostAllowList{WorkspaceID: workspaceID, HostID: hostID, HostGeneration: generation, Service: service, Lines: lines, SeenAt: seenAt}
}

// Lacks says that the Host, as it was seen, did not allow all of needed.
func (l HostAllowList) Lacks(needed []string) bool {
	return !l.Service || slices.ContainsFunc(needed, func(line string) bool { return !slices.Contains(l.Lines, line) })
}

// Validate checks a record before it is stored.
func (l HostAllowList) Validate() error {
	if l.WorkspaceID <= 0 || l.HostID.Validate() != nil || l.HostGeneration == 0 || l.SeenAt.IsZero() ||
		len(strings.Join(l.Lines, "\n")) > MaxAllowFileBytes {
		return fmt.Errorf("%w: invalid Host allow list record", ErrInvalidResource)
	}
	return nil
}

// ErrHostAllowListNotFound means no list of the Host was seen.
var ErrHostAllowListNotFound = errors.New("host allow list not seen")

// HostAllowListRepository stores the last list seen for each Host.
type HostAllowListRepository interface {
	// SaveHostAllowList replaces the record. A Host that is gone is ignored.
	SaveHostAllowList(ctx context.Context, list HostAllowList) error
	// GetHostAllowList returns ErrHostAllowListNotFound when none is stored.
	GetHostAllowList(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID) (*HostAllowList, error)
}
