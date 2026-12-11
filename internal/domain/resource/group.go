package resource

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Host Group bounds (ADR-071 §7).
const (
	MaxHostGroups    = 200
	MaxGroupIncludes = 20
	MaxGroupDepth    = 5
	MaxGroupReach    = 20
	// MaxSelectionPackageNames is the most package names one resolution can
	// test: those of a rule's selector and of every group it reaches.
	MaxSelectionPackageNames = domain.MaxSelectorRequirements * (MaxGroupReach + 1)
	maxGroupName             = 63
	maxGroupDescription      = 512
)

var (
	ErrHostGroupNotFound = errors.New("host group not found")
	// ErrHostGroupInUse refuses deleting a group that another group includes.
	ErrHostGroupInUse = errors.New("another host group includes this group")
)

var groupNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9_.-]*[a-z0-9])?$`)

// HostGroup is a saved selector that may include other groups of its
// workspace (ADR-071). Membership is computed at each resolution, never
// stored.
type HostGroup struct {
	ID          ID                 `json:"id"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	Selector    string             `json:"selector,omitempty"`
	Includes    []ID               `json:"includes"`
	Revision    uint64             `json:"revision"`
	CreatedAt   time.Time          `json:"createdAt"`
	UpdatedAt   time.Time          `json:"updatedAt"`
	CreatedBy   int                `json:"createdBy"`
}

// HostGroupSpec is the definition a caller writes. Includes names other groups
// by ID or name; they are stored by ID.
type HostGroupSpec struct {
	Description string   `json:"description,omitempty"`
	Selector    string   `json:"selector,omitempty"`
	Includes    []string `json:"includes,omitempty"`
}

// HostGroupRepository stores Host Groups. Writes in one workspace are
// serialized and refuse a change that would form a cycle or exceed a bound.
type HostGroupRepository interface {
	// CreateHostGroup resolves includes, sets group.Includes and stores group.
	CreateHostGroup(ctx context.Context, group *HostGroup, includes []string) error
	// GetHostGroup finds a group by ID or name.
	GetHostGroup(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*HostGroup, error)
	// ListHostGroups returns groups ordered by ID, after the given ID.
	ListHostGroups(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]HostGroup, error)
	// UpdateHostGroup replaces the definition of the group at revision expected.
	UpdateHostGroup(ctx context.Context, cmd UpdateHostGroupCommand) (*HostGroup, error)
	DeleteHostGroup(ctx context.Context, workspaceID domain.WorkspaceID, id ID, expected uint64) error
}

// NewHostGroup builds a group without its includes, which the repository
// resolves.
func NewHostGroup(workspaceID domain.WorkspaceID, name string, spec HostGroupSpec, actor int, now time.Time) (*HostGroup, error) {
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	if len(name) > maxGroupName || !groupNamePattern.MatchString(name) {
		return nil, fmt.Errorf("%w: a group name is 1 to %d characters of a-z, 0-9, '_', '.' and '-', starting and ending with a letter or digit", domain.ErrInvalidInput, maxGroupName)
	}
	if _, err := ParseResourceID(name); err == nil {
		return nil, fmt.Errorf("%w: a group name cannot have the form of a resource ID", domain.ErrInvalidInput)
	}
	group := &HostGroup{ID: id, WorkspaceID: workspaceID, Name: name, Includes: []ID{}, Revision: 1,
		CreatedAt: now.UTC(), UpdatedAt: now.UTC(), CreatedBy: actor}
	if err := group.Define(spec); err != nil {
		return nil, err
	}
	return group, nil
}

// Define sets the description and selector from spec and checks the limits
// that need no other group.
func (g *HostGroup) Define(spec HostGroupSpec) error {
	description, selector := strings.TrimSpace(spec.Description), strings.TrimSpace(spec.Selector)
	if len(description) > maxGroupDescription {
		return fmt.Errorf("%w: a group description is at most %d characters", domain.ErrInvalidInput, maxGroupDescription)
	}
	if selector == "" && len(spec.Includes) == 0 {
		return fmt.Errorf("%w: a group needs a selector or at least one included group", domain.ErrInvalidInput)
	}
	// Repeats are removed on resolution; this only bounds the work done there.
	if len(spec.Includes) > MaxGroupIncludes {
		return fmt.Errorf("%w: a group includes at most %d groups", domain.ErrInvalidInput, MaxGroupIncludes)
	}
	if selector != "" {
		parsed, err := domain.ParseSelector(selector)
		if err != nil {
			return err
		}
		if err := ValidateHostSelector(parsed); err != nil {
			return err
		}
		selector = parsed.String()
	}
	g.Description, g.Selector = description, selector
	return nil
}

// ResolveGroupIncludes turns IDs and names into the sorted, distinct IDs of
// groups in groups, which holds one workspace.
func ResolveGroupIncludes(refs []string, groups map[ID]HostGroup) ([]ID, error) {
	byName := make(map[string]ID, len(groups))
	for id, group := range groups {
		byName[group.Name] = id
	}
	ids := make([]ID, 0, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		id, ok := byName[ref]
		if parsed, err := ParseResourceID(ref); err == nil {
			_, ok = groups[parsed]
			id = parsed
		}
		if !ok {
			return nil, fmt.Errorf("%w: unknown included group %q", domain.ErrInvalidInput, truncateRef(ref))
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func truncateRef(ref string) string {
	if len(ref) > maxGroupName {
		return ref[:maxGroupName] + "..."
	}
	return ref
}

// CheckHostGroups verifies every group of one workspace: no group includes
// itself directly or through others, and none exceeds the depth or reach
// bound.
func CheckHostGroups(groups map[ID]HostGroup) error {
	depths := make(map[ID]int, len(groups))
	visiting := map[ID]bool{}
	var depth func(ID) (int, error)
	depth = func(id ID) (int, error) {
		if known, ok := depths[id]; ok {
			return known, nil
		}
		group, ok := groups[id]
		if !ok {
			return 0, fmt.Errorf("%w: unknown included group", domain.ErrInvalidInput)
		}
		if visiting[id] {
			return 0, fmt.Errorf("%w: group %q would include itself", domain.ErrInvalidInput, group.Name)
		}
		visiting[id] = true
		defer delete(visiting, id)
		deepest := 0
		for _, included := range group.Includes {
			d, err := depth(included)
			if err != nil {
				return 0, err
			}
			deepest = max(deepest, d)
		}
		depths[id] = deepest + 1
		return deepest + 1, nil
	}
	ids := make([]ID, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	slices.Sort(ids) // report the same group every time
	for _, id := range ids {
		d, err := depth(id)
		if err != nil {
			return err
		}
		if d > MaxGroupDepth {
			return fmt.Errorf("%w: group %q would nest deeper than %d", domain.ErrInvalidInput, groups[id].Name, MaxGroupDepth)
		}
	}
	// The graph is acyclic and shallow from here on.
	for _, id := range ids {
		reached := map[ID]bool{}
		pending := []ID{id}
		for len(pending) > 0 {
			next := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if !reached[next] {
				reached[next] = true
				pending = append(pending, groups[next].Includes...)
			}
		}
		if len(reached) > MaxGroupReach {
			return fmt.Errorf("%w: group %q would reach more than %d groups", domain.ErrInvalidInput, groups[id].Name, MaxGroupReach)
		}
	}
	return nil
}

// ExpandHostGroups returns the distinct selectors of the groups named by refs
// (names or IDs) and of every group they include, ordered by expression. The
// members of refs are the Hosts any of them matches (ADR-071 §2). groups holds
// one workspace. An unknown group, a cycle or an exceeded bound is an error.
func ExpandHostGroups(refs []string, groups map[ID]HostGroup) ([]*domain.Selector, error) {
	byName := make(map[string]ID, len(groups))
	for id, group := range groups {
		byName[group.Name] = id
	}
	pending := make([]ID, 0, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		id, ok := byName[ref]
		if parsed, err := ParseResourceID(ref); err == nil {
			_, ok = groups[parsed]
			id = parsed
		}
		if !ok {
			return nil, fmt.Errorf("%w: unknown group %q", domain.ErrInvalidInput, truncateRef(ref))
		}
		pending = append(pending, id)
	}
	reached := map[ID]HostGroup{}
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if _, seen := reached[id]; seen {
			continue
		}
		group, ok := groups[id]
		if !ok {
			return nil, fmt.Errorf("%w: unknown included group", domain.ErrInvalidInput)
		}
		reached[id] = group
		if len(reached) > MaxGroupReach {
			return nil, fmt.Errorf("%w: the rule reaches more than %d groups", domain.ErrInvalidInput, MaxGroupReach)
		}
		pending = append(pending, group.Includes...)
	}
	// Stored definitions are checked again, so damaged data cannot loop.
	if err := CheckHostGroups(reached); err != nil {
		return nil, err
	}
	expressions := make([]string, 0, len(reached))
	for _, group := range reached {
		if group.Selector != "" {
			expressions = append(expressions, group.Selector)
		}
	}
	slices.Sort(expressions)
	expressions = slices.Compact(expressions)
	selectors := make([]*domain.Selector, len(expressions))
	for i, expression := range expressions {
		selector, err := domain.ParseSelector(expression)
		if err != nil {
			return nil, err
		}
		selectors[i] = selector
	}
	return selectors, nil
}
