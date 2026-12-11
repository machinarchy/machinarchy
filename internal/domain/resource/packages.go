package resource

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// The package inventory is what an agent Host reported as installed
// (system.packages, ADR-070). Like facts it is an observation and untrusted
// input, bounded here whatever the agent enforced.

// ErrHostPackagesNotFound reports a Host with no stored inventory.
var ErrHostPackagesNotFound = errors.New("host package inventory not found")

// HostPackages is the latest package inventory of one Host.
type HostPackages struct {
	WorkspaceID domain.WorkspaceID `json:"-"`
	HostID      ID                 `json:"-"`
	CollectedAt time.Time          `json:"collectedAt"`
	// Manager is the package manager read: dpkg or rpm.
	Manager string `json:"manager"`
	// Truncated reports that at least one installed package was left out.
	Truncated bool          `json:"truncated"`
	Packages  []HostPackage `json:"packages"`
}

// HostPackage is one installed package. A name may appear more than once.
type HostPackage struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	Architecture string `json:"architecture,omitempty"`
}

// PackageSelection is the part of a Host's inventory a selector reads: the
// versions of the packages it names, and whether the inventory is truncated.
type PackageSelection struct {
	Truncated bool
	// Installed maps a requested name to its versions. A name that is not
	// listed has no entry.
	Installed map[string][]string
}

// Versions implements domain.PackageField. A nil selection is a Host without
// an inventory: nothing is installed as far as known, and that is not complete.
func (p *PackageSelection) Versions(name string) ([]string, bool) {
	if p == nil {
		return nil, false
	}
	return p.Installed[name], !p.Truncated
}

// HostPackagesRepository persists the latest inventory of each Host.
type HostPackagesRepository interface {
	// SaveHostPackages replaces the stored inventory as a whole with a newer
	// one. An older or repeated one, and one of a Host that no longer exists
	// in the workspace, is dropped without an error.
	SaveHostPackages(ctx context.Context, packages HostPackages) error
	// GetHostPackages returns ErrHostPackagesNotFound when none is stored.
	// The packages are ordered by name, version and architecture.
	GetHostPackages(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID) (*HostPackages, error)
	// ListPackageSelections reads only the named packages (at most
	// MaxSelectionPackageNames), matched exactly,
	// of at most MaxPageSize Hosts. A Host without an inventory is not in the
	// result; one that lists none of the names is.
	ListPackageSelections(ctx context.Context, workspaceID domain.WorkspaceID, hostIDs []ID, names []string) (map[ID]*PackageSelection, error)
	// ListHostsDueForPackages is ListHostsDueForFacts for the inventory: only
	// Hosts bound to an unrevoked agent that offers system.packages.
	ListHostsDueForPackages(ctx context.Context, cutoff time.Time, after HostKey, limit int) ([]FactsDueHost, error)
}

// Normalize sorts the packages and drops repeated entries.
func (p *HostPackages) Normalize() {
	slices.SortFunc(p.Packages, func(a, b HostPackage) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Version, b.Version), cmp.Compare(a.Architecture, b.Architecture))
	})
	p.Packages = slices.Compact(p.Packages)
}

// Validate checks an inventory received at now. An empty one is refused: it
// would read as "nothing is installed".
func (p HostPackages) Validate(now time.Time) error {
	if p.WorkspaceID <= 0 || p.HostID.Validate() != nil {
		return fmt.Errorf("%w: an inventory needs a workspace and a Host", ErrInvalidResource)
	}
	if p.CollectedAt.Year() < 2000 || p.CollectedAt.After(now.Add(MaxFactClockSkew)) {
		return fmt.Errorf("%w: inventory collection time is missing, too old or in the future", ErrInvalidResource)
	}
	if p.Manager != agentv1.PackageManagerDpkg && p.Manager != agentv1.PackageManagerRPM {
		return fmt.Errorf("%w: unknown package manager", ErrInvalidResource)
	}
	if len(p.Packages) == 0 || len(p.Packages) > agentv1.MaxPackages {
		return fmt.Errorf("%w: an inventory has 1 to %d packages", ErrInvalidResource, agentv1.MaxPackages)
	}
	for _, item := range p.Packages {
		if !validPackageText(item.Name, agentv1.MaxPackageName) || !validPackageText(item.Version, agentv1.MaxPackageVersion) ||
			item.Architecture != "" && !validPackageText(item.Architecture, agentv1.MaxPackageArchitecture) {
			return fmt.Errorf("%w: a package has an invalid name, version or architecture", ErrInvalidResource)
		}
	}
	return nil
}

func validPackageText(value string, maxLength int) bool {
	return value != "" && len(value) <= maxLength && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}
