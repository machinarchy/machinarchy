package service

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// EnvironmentNames resolves environment IDs to names for the "environment"
// selector field.
type EnvironmentNames interface {
	ListEnvironments(ctx context.Context, workspaceID domain.WorkspaceID) ([]*domain.Environment, error)
}

// HostQuery filters a Host listing. Selector uses the shared selector syntax
// (see domain.Selector and resource.Host.SelectorField).
type HostQuery struct {
	Selector      string
	EnvironmentID int
	// Group is one Host Group, by name or ID, narrowed by Selector (ADR-071).
	Group string
	Phase resource.HostPhase
	After resource.ID
	Limit int
}

// ListHosts lists Hosts. A token limited to some environments sees only Hosts
// in them (ADR-111 §5). Its page is filled from later pages of the inventory,
// so an empty page never hides more results behind a cursor.
func (s *HostService) ListHosts(ctx context.Context, principal domain.Principal, query HostQuery) (*resource.Page[resource.Host], error) {
	page, err := s.listHosts(ctx, principal, query)
	if err != nil || !principal.Scoped() {
		return page, err
	}
	limit := resource.PageLimit(query.Limit)
	out := &resource.Page[resource.Host]{Items: []resource.Host{}}
	for {
		for _, host := range page.Items {
			if principal.SeesEnvironment(host.Metadata.EnvironmentID) {
				out.Items = append(out.Items, host)
			}
		}
		if len(out.Items) >= limit {
			out.Items = out.Items[:limit]
			out.NextCursor = string(out.Items[limit-1].Metadata.ID)
			return out, nil
		}
		if page.NextCursor == "" {
			return out, nil
		}
		query.After = resource.ID(page.NextCursor)
		if page, err = s.listHosts(ctx, principal, query); err != nil {
			return nil, err
		}
	}
}

//nolint:gocognit // predates the limit; split when next reworked
func (s *HostService) listHosts(ctx context.Context, principal domain.Principal, query HostQuery) (*resource.Page[resource.Host], error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	limit := resource.PageLimit(query.Limit)
	filter := resource.HostListFilter{WorkspaceID: principal.WorkspaceID, EnvironmentID: query.EnvironmentID,
		Phase: query.Phase, After: query.After, Limit: limit}
	group := strings.TrimSpace(query.Group)
	if strings.TrimSpace(query.Selector) == "" && group == "" {
		hosts, err := s.hosts.ListHosts(ctx, filter)
		if err != nil {
			return nil, err
		}
		page := &resource.Page[resource.Host]{Items: hosts}
		if len(hosts) == limit {
			page.NextCursor = string(hosts[len(hosts)-1].Metadata.ID)
		}
		return page, nil
	}

	var selector *domain.Selector
	var err error
	if strings.TrimSpace(query.Selector) != "" {
		if selector, err = domain.ParseSelector(query.Selector); err != nil {
			return nil, err
		}
		if err := s.targets.checkHostSelector(selector); err != nil {
			return nil, err
		}
	}
	var members []*domain.Selector
	if group != "" {
		if members, err = s.targets.groupSelectors(ctx, principal.WorkspaceID, []string{group}); err != nil {
			return nil, err
		}
	}
	selectors := append([]*domain.Selector{selector}, members...)
	environments, err := s.targets.environmentNames(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, err
	}
	// Label requirements run in the database (A-12); the selector is still
	// applied to every candidate, which keeps built-in fields and wildcards
	// exact. Without label requirements this reads the inventory in pages
	// until the page is full, bounded by the request's deadline.
	filter.Labels = selector.LabelConstraints(resource.IsHostBuiltinField)
	if len(members) == 1 { // with several, no one member's labels bind them all
		filter.Labels = append(filter.Labels, members[0].LabelConstraints(resource.IsHostBuiltinField)...)
	}
	filter.Limit = resource.MaxPageSize
	page := &resource.Page[resource.Host]{Items: []resource.Host{}}
	for {
		batch, err := s.hosts.ListHosts(ctx, filter)
		if err != nil {
			return nil, err
		}
		facts, err := s.targets.selectorFacts(ctx, principal.WorkspaceID, batch, selectors...)
		if err != nil {
			return nil, err
		}
		packages, err := s.targets.selectorPackages(ctx, principal.WorkspaceID, batch, selectors...)
		if err != nil {
			return nil, err
		}
		for i := range batch {
			filter.After = batch[i].Metadata.ID
			field := batch[i].SelectorField(environments[batch[i].Metadata.EnvironmentID], facts[batch[i].Metadata.ID])
			versions := packages[batch[i].Metadata.ID].Versions
			matches := func(s *domain.Selector) bool { return s.Matches(field, versions) }
			if (group == "" || slices.ContainsFunc(members, matches)) && (selector == nil || matches(selector)) {
				page.Items = append(page.Items, batch[i])
				if len(page.Items) == limit {
					page.NextCursor = string(filter.After)
					return page, nil
				}
			}
		}
		if len(batch) < filter.Limit {
			return page, nil // end of inventory
		}
	}
}

func (s *HostService) DeleteHost(ctx context.Context, principal domain.Principal, id resource.ID, revision uint64) error {
	if err := authorizeHostWrite(principal); err != nil {
		return err
	}
	if err := s.scope.requireHostIn(ctx, principal, domain.PermissionInventoryWrite, id); err != nil {
		return err
	}
	if err := s.scope.guardHost(ctx, principal.WorkspaceID, id); err != nil {
		return err
	}
	return s.hosts.DeleteHost(ctx, principal.WorkspaceID, id, revision)
}

// SetHostLabels replaces a Host's labels. Labels never change where a
// credential is presented, so inventory:write is sufficient.
func (s *HostService) SetHostLabels(ctx context.Context, principal domain.Principal, id resource.ID, revision uint64, labels map[string]string) (*resource.Host, error) {
	if err := authorizeHostWrite(principal); err != nil {
		return nil, err
	}
	if err := s.scope.requireHostIn(ctx, principal, domain.PermissionInventoryWrite, id); err != nil {
		return nil, err
	}
	host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if host.Metadata.Revision != revision {
		return nil, resource.ErrConflict
	}
	if err = s.hosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{
		WorkspaceID:      principal.WorkspaceID,
		ID:               id,
		ExpectedRevision: revision,
		Name:             host.Metadata.Name,
		EnvironmentID:    host.Metadata.EnvironmentID,
		Labels:           labels,
		Now:              time.Now().UTC(),
	}); err != nil {
		return nil, err
	}
	return s.hosts.GetHost(ctx, principal.WorkspaceID, id)
}

// AccessProfileView is a profile with its current revision. The spec holds a
// SecretRef (ID and version), never secret material.
type AccessProfileView struct {
	resource.AccessProfile
	Spec resource.AccessProfileSpec `json:"spec"`
	// PublicKey and Fingerprint are set when the pinned version is a key the
	// server generated, and only for an owner (ADR-108 §2).
	GeneratedPublicKey
}

func (s *AccessProfileService) GetAccessProfile(ctx context.Context, principal domain.Principal, id resource.ID) (*AccessProfileView, error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	profile, err := s.profiles.GetAccessProfile(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if profile.DeletedAt != nil {
		return nil, resource.ErrAccessProfileNotFound
	}
	revision, err := s.profiles.GetAccessProfileRevision(ctx, principal.WorkspaceID, id, profile.CurrentRevision)
	if err != nil {
		return nil, err
	}
	return &AccessProfileView{AccessProfile: *profile, Spec: revision.Spec, GeneratedPublicKey: s.publicKeyOfPinned(ctx, principal, revision.Spec.Credential)}, nil
}

func (s *AccessProfileService) ListAccessProfiles(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.AccessProfile], error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	profiles, err := s.profiles.ListAccessProfiles(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.AccessProfile]{Items: profiles}
	if len(profiles) == limit {
		page.NextCursor = string(profiles[len(profiles)-1].ID)
	}
	return page, nil
}

// CheckDefaultAccess checks that the principal may make id the access entry that
// new hosts of an environment get (ADR-128 §7), and that the entry may be one.
// "" takes a default away. It hands a credential of an owner to hosts that others
// bring in, so it needs an owner in a login session, never a token.
func (s *AccessProfileService) CheckDefaultAccess(ctx context.Context, principal domain.Principal, id string) error {
	if err := authorizeProfileOwner(principal); err != nil {
		return err
	}
	if principal.APITokenID != 0 {
		return ErrAccessProfileOwnerRequired
	}
	if id == "" {
		return nil
	}
	spec, err := defaultAccessSpec(ctx, s.profiles, principal.WorkspaceID, resource.ID(id))
	if err != nil {
		return err
	}
	if !spec.MayBeDefault() {
		return resource.ErrDefaultAccessNeedsKey
	}
	return nil
}

func defaultAccessSpec(ctx context.Context, profiles resource.AccessProfileRepository, workspaceID domain.WorkspaceID, id resource.ID) (*resource.AccessProfileSpec, error) {
	profile, err := profiles.GetAccessProfile(ctx, workspaceID, id)
	if err != nil {
		return nil, err
	}
	if profile.DeletedAt != nil {
		return nil, resource.ErrAccessProfileNotFound
	}
	revision, err := profiles.GetAccessProfileRevision(ctx, workspaceID, id, profile.CurrentRevision)
	if err != nil {
		return nil, err
	}
	return &revision.Spec, nil
}

// DeleteAccessProfile tombstones an unused profile. It fails with ErrConflict
// while any Host is bound to it.
func (s *AccessProfileService) DeleteAccessProfile(ctx context.Context, principal domain.Principal, id resource.ID) error {
	if err := authorizeProfileOwner(principal); err != nil {
		return err
	}
	return s.profiles.DeleteAccessProfile(ctx, principal.WorkspaceID, id, principal.UserID, time.Now().UTC())
}

func (s *OperationService) listOperations(ctx context.Context, principal domain.Principal, filter resource.OperationListFilter) (*resource.Page[resource.OperationSummary], error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	filter.WorkspaceID = principal.WorkspaceID
	filter.Limit = resource.PageLimit(filter.Limit)
	filter.Environments = nil
	if principal.Scoped() {
		// The database leaves out what operationEnvironments hides, so the
		// runs of other environments are never opened (ADR-111 §5).
		filter.Environments = make([]int, 0, len(principal.TokenEnvironments))
		for id := range principal.TokenEnvironments {
			filter.Environments = append(filter.Environments, id)
		}
	}
	summaries, err := s.operations.ListOperations(ctx, filter)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.OperationSummary]{Items: summaries}
	if len(summaries) == filter.Limit {
		page.NextCursor = summaries[len(summaries)-1].Cursor
	}
	return page, nil
}

// PreviewTargets resolves rule against the workspace's managed Hosts without
// doing anything to them.
func (s *HostService) PreviewTargets(ctx context.Context, principal domain.Principal, rule domain.TargetRule) (*resource.HostTargetSet, error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	return s.targets.resolveTargetsFor(ctx, principal, rule)
}

// resolveTargetsFor resolves rule over the Hosts the principal can see: a
// token limited to some environments resolves over those alone, so a Host of
// another environment is in no list, count or hash and a name that points at it
// is an unknown one (ADR-111 §5, ADR-112 §1).
func (s *targetResolver) resolveTargetsFor(ctx context.Context, principal domain.Principal, rule domain.TargetRule) (*resource.HostTargetSet, error) {
	if !principal.Scoped() {
		return s.resolveTargets(ctx, principal.WorkspaceID, rule)
	}
	return s.resolveVisibleTargets(ctx, principal.WorkspaceID, rule, principal.SeesEnvironment)
}

func (s *targetResolver) resolveTargets(ctx context.Context, workspaceID domain.WorkspaceID, rule domain.TargetRule) (*resource.HostTargetSet, error) {
	return s.resolveVisibleTargets(ctx, workspaceID, rule, nil)
}

// resolveVisibleTargets resolves rule over the Hosts whose environment passes
// visible (nil: every Host).
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *targetResolver) resolveVisibleTargets(ctx context.Context, workspaceID domain.WorkspaceID, rule domain.TargetRule, visible func(environmentID int) bool) (*resource.HostTargetSet, error) {
	if err := rule.Validate(); err != nil {
		return nil, err
	}
	selector, err := rule.ParsedSelector()
	if err != nil {
		return nil, err
	}
	if err := s.checkHostSelector(selector); err != nil {
		return nil, err
	}
	var members []*domain.Selector
	if len(rule.Groups) > 0 {
		if members, err = s.groupSelectors(ctx, workspaceID, rule.Groups); err != nil {
			return nil, err
		}
	}
	selectors := append([]*domain.Selector{selector}, members...)
	// Load only the candidates: every Host for an explicit "all", Hosts that
	// pass the label constraints (A-12) of the selector or of a group's, and
	// the Hosts named in include and exclude. ResolveHostTargets then applies
	// the rule exactly.
	environments, err := s.environmentNames(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	seen := map[resource.ID]bool{}
	hosts := make([]resource.Host, 0)
	facts := map[resource.ID]*resource.HostFacts{}
	packages := map[resource.ID]*resource.PackageSelection{}
	// collect adds the Hosts of filter for which keep is true (nil: all).
	collect := func(filter resource.HostListFilter, keep func(*resource.Host) bool) error {
		filter.WorkspaceID, filter.Limit = workspaceID, resource.MaxPageSize
		for {
			batch, err := s.hosts.ListHosts(ctx, filter)
			if err != nil {
				return err
			}
			batchFacts, err := s.selectorFacts(ctx, workspaceID, batch, selectors...)
			if err != nil {
				return err
			}
			batchPackages, err := s.selectorPackages(ctx, workspaceID, batch, selectors...)
			if err != nil {
				return err
			}
			for i := range batch {
				// A Host keeps the facts and packages it was first kept with,
				// and carries them into ResolveHostTargets.
				id := batch[i].Metadata.ID
				if visible != nil && !visible(batch[i].Metadata.EnvironmentID) {
					continue
				}
				if seen[id] {
					continue
				}
				if f := batchFacts[id]; f != nil {
					facts[id] = f
				}
				if p := batchPackages[id]; p != nil {
					packages[id] = p
				}
				if keep != nil && !keep(&batch[i]) {
					delete(facts, id)
					delete(packages, id)
					continue
				}
				seen[id] = true
				hosts = append(hosts, batch[i])
			}
			if len(hosts) > resource.MaxTargetHosts {
				return fmt.Errorf("%w: the selection covers more than %d hosts; narrow it", domain.ErrInvalidInput, resource.MaxTargetHosts)
			}
			if len(batch) < filter.Limit {
				return nil
			}
			filter.After = batch[len(batch)-1].Metadata.ID
		}
	}
	matches := func(host *resource.Host, selector *domain.Selector) bool {
		return selector.Matches(host.SelectorField(environments[host.Metadata.EnvironmentID], facts[host.Metadata.ID]),
			packages[host.Metadata.ID].Versions)
	}
	var narrow []domain.LabelConstraint
	if selector != nil {
		narrow = selector.LabelConstraints(resource.IsHostBuiltinField)
	}
	switch {
	case rule.All:
		err = collect(resource.HostListFilter{}, nil)
	case len(rule.Groups) > 0:
		// One query per member selector, each narrowed by its own labels: one
		// selector's labels must not drop another's members. If any has none,
		// a single pass reads what all of them need.
		filters := make([]resource.HostListFilter, 0, len(members))
		for _, member := range members {
			own := member.LabelConstraints(resource.IsHostBuiltinField)
			if len(own) == 0 {
				filters = []resource.HostListFilter{{Labels: narrow}}
				break
			}
			filters = append(filters, resource.HostListFilter{Labels: append(own, narrow...)})
		}
		keep := func(host *resource.Host) bool {
			return slices.ContainsFunc(members, func(member *domain.Selector) bool { return matches(host, member) }) &&
				(selector == nil || matches(host, selector))
		}
		for _, filter := range filters {
			if err = collect(filter, keep); err != nil {
				break
			}
		}
	case selector != nil:
		err = collect(resource.HostListFilter{Labels: narrow}, func(host *resource.Host) bool { return matches(host, selector) })
	}
	if err != nil {
		return nil, err
	}
	if named := append(append([]string(nil), rule.Include...), rule.Exclude...); len(named) > 0 && !rule.All {
		if err := collect(resource.HostListFilter{Lookup: named}, nil); err != nil {
			return nil, err
		}
	}
	return resource.ResolveHostTargets(rule, hosts, environments, facts, packages, members...)
}

// resolveAmong resolves rule over the given Hosts alone, which need not be
// stored as they are given. An include that is none of them is unknown.
func (s *targetResolver) resolveAmong(ctx context.Context, workspaceID domain.WorkspaceID, rule domain.TargetRule, hosts []resource.Host, environments map[int]string) (*resource.HostTargetSet, error) {
	selector, err := rule.ParsedSelector()
	if err != nil {
		return nil, err
	}
	if err := s.checkHostSelector(selector); err != nil {
		return nil, err
	}
	var members []*domain.Selector
	if len(rule.Groups) > 0 {
		if members, err = s.groupSelectors(ctx, workspaceID, rule.Groups); err != nil {
			return nil, err
		}
	}
	selectors := append([]*domain.Selector{selector}, members...)
	facts := map[resource.ID]*resource.HostFacts{}
	packages := map[resource.ID]*resource.PackageSelection{}
	for page := range slices.Chunk(hosts, resource.MaxPageSize) {
		pageFacts, err := s.selectorFacts(ctx, workspaceID, page, selectors...)
		if err != nil {
			return nil, err
		}
		maps.Copy(facts, pageFacts)
		pagePackages, err := s.selectorPackages(ctx, workspaceID, page, selectors...)
		if err != nil {
			return nil, err
		}
		maps.Copy(packages, pagePackages)
	}
	return resource.ResolveHostTargets(rule, hosts, environments, facts, packages, members...)
}

// groupSelectors expands refs against the workspace's group definitions, read
// in one statement, and refuses a selector this server cannot evaluate.
func (s *targetResolver) groupSelectors(ctx context.Context, workspaceID domain.WorkspaceID, refs []string) ([]*domain.Selector, error) {
	if s.groups == nil {
		return nil, errNoHostGroups
	}
	// One page holds every group of a workspace (MaxHostGroups).
	list, err := s.groups.ListHostGroups(ctx, workspaceID, "", resource.MaxPageSize)
	if err != nil {
		return nil, err
	}
	groups := make(map[resource.ID]resource.HostGroup, len(list))
	for _, group := range list {
		groups[group.ID] = group
	}
	selectors, err := resource.ExpandHostGroups(refs, groups)
	if err != nil {
		return nil, err
	}
	for _, selector := range selectors {
		if err := s.checkHostSelector(selector); err != nil {
			return nil, err
		}
	}
	return selectors, nil
}

// checkHostSelector refuses a selector this server cannot evaluate: without a
// facts store every Host would look as if it had reported nothing.
func (s *targetResolver) checkHostSelector(selector *domain.Selector) error {
	if err := resource.ValidateHostSelector(selector); err != nil {
		return err
	}
	if s.facts == nil && resource.SelectorUsesFacts(selector) {
		return fmt.Errorf("%w: this server stores no host facts", domain.ErrInvalidInput)
	}
	if s.packages == nil && len(resource.SelectorPackageNames(selector)) > 0 {
		return fmt.Errorf("%w: this server stores no package inventories", domain.ErrInvalidInput)
	}
	return nil
}

// selectorFacts reads the facts of a page of Hosts when a selector tests any.
func (s *targetResolver) selectorFacts(ctx context.Context, workspaceID domain.WorkspaceID, hosts []resource.Host, selectors ...*domain.Selector) (map[resource.ID]*resource.HostFacts, error) {
	if !resource.SelectorUsesFacts(selectors...) {
		return nil, nil
	}
	ids := make([]resource.ID, len(hosts))
	for i := range hosts {
		ids[i] = hosts[i].Metadata.ID
	}
	return s.facts.ListHostFacts(ctx, workspaceID, ids)
}

// selectorPackages reads, for a page of Hosts, only the packages the selectors
// name.
func (s *targetResolver) selectorPackages(ctx context.Context, workspaceID domain.WorkspaceID, hosts []resource.Host, selectors ...*domain.Selector) (map[resource.ID]*resource.PackageSelection, error) {
	names := resource.SelectorPackageNames(selectors...)
	if len(names) == 0 {
		return nil, nil
	}
	ids := make([]resource.ID, len(hosts))
	for i := range hosts {
		ids[i] = hosts[i].Metadata.ID
	}
	return s.packages.ListPackageSelections(ctx, workspaceID, ids, names)
}

func (s *targetResolver) environmentNames(ctx context.Context, workspaceID domain.WorkspaceID) (map[int]string, error) {
	names := map[int]string{}
	if s.environments == nil {
		return names, nil
	}
	environments, err := s.environments.ListEnvironments(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for _, environment := range environments {
		names[environment.ID] = environment.Name
	}
	return names, nil
}

func authorizeRead(principal domain.Principal, permission domain.Permission) error {
	if principal.WorkspaceID <= 0 || !principal.Role.Allows(permission) {
		return domain.ErrPermissionDenied
	}
	return nil
}
