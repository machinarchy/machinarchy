package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// MaxTargetHosts bounds how many managed Hosts one target resolution scans.
const MaxTargetHosts = 10000

// ErrTargetsChanged reports that the Hosts a rule resolves to differ from the
// set the caller previewed and approved.
var ErrTargetsChanged = errors.New("the targeted hosts changed since they were previewed")

// hostFactFields are the selector keys that test stored facts.
var hostFactFields = map[string]func(*HostFacts) string{
	"facts.os":         func(f *HostFacts) string { return f.OSPlatform },
	"facts.os_name":    func(f *HostFacts) string { return f.OSName },
	"facts.os_version": func(f *HostFacts) string { return f.OSVersion },
	"facts.kernel":     func(f *HostFacts) string { return f.Kernel },
	"facts.arch":       func(f *HostFacts) string { return f.Architecture },
	"facts.cpus": func(f *HostFacts) string {
		if f.LogicalCPUs == 0 {
			return ""
		}
		return strconv.Itoa(f.LogicalCPUs)
	},
}

// customFactPrefix starts the selector keys that test custom facts.
const customFactPrefix = domain.FactSelectorPrefix + "custom."

// SelectorPackageNames returns the package names the selectors test, sorted
// and without repeats. Nil selectors test none.
func SelectorPackageNames(selectors ...*domain.Selector) []string {
	var names []string
	for _, selector := range selectors {
		for _, key := range selector.Keys() {
			if name, ok := strings.CutPrefix(key, domain.PackageSelectorPrefix); ok {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ValidateHostSelector refuses a facts key that no Host can have, so that a
// typo is an error rather than an empty (or, with "!", a complete) selection.
// Any well-formed custom key and any package name are accepted: what Hosts
// define or install is not known here.
func ValidateHostSelector(selector *domain.Selector) error {
	for _, key := range selector.Keys() {
		if name, custom := strings.CutPrefix(key, customFactPrefix); custom && ValidCustomFactKey(name) {
			continue
		}
		if name, ok := strings.CutPrefix(key, domain.PackageSelectorPrefix); ok && name != "" {
			continue
		}
		if _, known := hostFactFields[key]; !known && domain.IsFactSelectorKey(key) {
			names := make([]string, 0, len(hostFactFields))
			for name := range hostFactFields {
				names = append(names, name)
			}
			sort.Strings(names)
			names = append(names, customFactPrefix+"<key>", domain.PackageSelectorPrefix+"<name>")
			return fmt.Errorf("%w: unknown fact in the selector; use one of %s", domain.ErrInvalidInput, strings.Join(names, ", "))
		}
	}
	return nil
}

// RuleEnvironment returns the name of the environment that every Host of the
// rule is in, now and later: its selector asks for it and no Host is included
// by name. It is "" when the rule does not say so. Names ignore case.
func RuleEnvironment(rule domain.TargetRule) string {
	selector, err := rule.ParsedSelector()
	if err != nil || len(rule.Include) > 0 {
		return ""
	}
	return selector.Only("environment")
}

// SelectorUsesFacts reports whether matching any of the selectors needs Host
// facts.
func SelectorUsesFacts(selectors ...*domain.Selector) bool {
	return slices.ContainsFunc(selectors, func(selector *domain.Selector) bool {
		return slices.ContainsFunc(selector.Keys(), domain.IsFactSelectorKey)
	})
}

// IsHostBuiltinField reports whether key is a built-in Host selector field or
// a fact rather than a label (see SelectorField).
func IsHostBuiltinField(key string) bool {
	if domain.IsFactSelectorKey(key) {
		return true
	}
	switch key {
	case "id", "name", "environment", "phase", "presence", "profile":
		return true
	}
	return false
}

// SelectorField exposes a managed Host to the shared selector syntax.
// Built-in fields: id, name, environment, phase, presence and profile (the
// Access Profile ID); name, environment, phase and presence ignore case. Keys
// starting with "facts." read facts (nil when none are known) and ignore case.
// Any other key is a label (case-sensitive).
func (h *Host) SelectorField(environmentName string, facts *HostFacts) domain.SelectorField {
	return func(key string) (string, bool, bool) {
		if name, custom := strings.CutPrefix(key, customFactPrefix); custom {
			if facts == nil {
				return "", false, true
			}
			value, present := facts.Custom[name]
			return value, present, true
		}
		if domain.IsFactSelectorKey(key) {
			read, known := hostFactFields[key]
			if !known || facts == nil {
				return "", false, true
			}
			value := read(facts)
			return value, value != "", true
		}
		switch key {
		case "id":
			return string(h.Metadata.ID), true, false
		case "name":
			return h.Metadata.Name, h.Metadata.Name != "", true
		case "environment":
			return environmentName, environmentName != "", true
		case "phase":
			return string(h.Status.Phase), h.Status.Phase != "", true
		case "presence":
			return string(h.Spec.Presence), h.Spec.Presence != "", true
		case "profile":
			return string(h.Spec.AccessProfileID), h.Spec.AccessProfileID != "", false
		}
		value, present := h.Metadata.Labels[key]
		return value, present, false
	}
}

// HostTargetSet is the result of resolving a TargetRule against managed Hosts.
type HostTargetSet struct {
	Matched         []Host   `json:"hosts"`
	Excluded        []Host   `json:"excluded"`
	UnknownIncludes []string `json:"unknownIncludes"`
	UnknownExcludes []string `json:"unknownExcludes"`
	// TargetsHash identifies the exact Host IDs and generations matched, so a
	// submission can require that it runs on what was reviewed.
	TargetsHash string `json:"targetsHash"`
	// Groups echoes the rule's groups. A client that sends groups requires it:
	// a server that does not resolve them drops the field (ADR-071 §3).
	Groups []string `json:"groups,omitempty"`
	// LeftOut are the hosts the rule selects that the previewed task cannot
	// run on. Only a preview of a program has any.
	LeftOut []LeftOutHost `json:"leftOut,omitempty"`
	// Run says what would happen to the previewed run. It is missing when the
	// preview named no run, or the caller may not run it on these hosts.
	Run *RunForecast `json:"run,omitempty"`
}

// ResolveHostTargets applies rule to hosts. Include and Exclude entries are
// Host IDs or names (names ignore case). environments maps IDs to names for
// the "environment" field and may be nil. facts holds the facts of the Hosts
// that have any and may be nil when the selector tests none; packages likewise
// holds the named packages of the Hosts that have an inventory. groups holds
// the selectors that rule.Groups expands to (see ExpandHostGroups).
func ResolveHostTargets(rule domain.TargetRule, hosts []Host, environments map[int]string, facts map[ID]*HostFacts,
	packages map[ID]*PackageSelection, groups ...*domain.Selector) (*HostTargetSet, error) {
	selector, err := rule.ParsedSelector()
	if err != nil {
		return nil, err
	}
	if err := ValidateHostSelector(selector); err != nil {
		return nil, err
	}
	byID := make(map[ID]int, len(hosts))
	byName := make(map[string]int, len(hosts))
	for i := range hosts {
		byID[hosts[i].Metadata.ID] = i
		byName[strings.ToLower(hosts[i].Metadata.Name)] = i
	}
	lookup := func(entry string) (int, bool) {
		entry = strings.TrimSpace(entry)
		if i, ok := byID[ID(entry)]; ok {
			return i, true
		}
		i, ok := byName[strings.ToLower(entry)]
		return i, ok
	}

	selected := map[int]bool{}
	for i := range hosts {
		field := hosts[i].SelectorField(environments[hosts[i].Metadata.EnvironmentID], facts[hosts[i].Metadata.ID])
		versions := packages[hosts[i].Metadata.ID].Versions
		matched := rule.All
		switch {
		case len(rule.Groups) > 0: // union of the groups, then narrow
			matched = slices.ContainsFunc(groups, func(group *domain.Selector) bool { return group.Matches(field, versions) }) &&
				(selector == nil || selector.Matches(field, versions))
		case !rule.All:
			matched = selector.Matches(field, versions)
		}
		if matched {
			selected[i] = true
		}
	}
	set := &HostTargetSet{Matched: []Host{}, Excluded: []Host{}, UnknownIncludes: []string{}, UnknownExcludes: []string{},
		Groups: slices.Clone(rule.Groups)}
	for _, entry := range rule.Include {
		if i, ok := lookup(entry); ok {
			selected[i] = true
		} else {
			set.UnknownIncludes = append(set.UnknownIncludes, strings.TrimSpace(entry))
		}
	}
	excluded := map[int]bool{}
	for _, entry := range rule.Exclude {
		if i, ok := lookup(entry); ok {
			excluded[i] = true
		} else {
			set.UnknownExcludes = append(set.UnknownExcludes, strings.TrimSpace(entry))
		}
	}
	for i := range selected {
		if excluded[i] {
			set.Excluded = append(set.Excluded, hosts[i])
		} else {
			set.Matched = append(set.Matched, hosts[i])
		}
	}
	sortHostsByName(set.Matched)
	sortHostsByName(set.Excluded)
	set.TargetsHash = HostTargetsHash(set.Matched)
	return set, nil
}

// HostTargetsHash digests the Host IDs and generations, independent of order.
func HostTargetsHash(hosts []Host) string {
	keys := make([]string, len(hosts))
	for i, host := range hosts {
		keys[i] = string(host.Metadata.ID) + "@" + strconv.FormatUint(host.Metadata.Generation, 10)
	}
	sort.Strings(keys)
	digest := sha256.New()
	for _, key := range keys {
		_, _ = digest.Write([]byte(strconv.Itoa(len(key)) + ":" + key + "|"))
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func sortHostsByName(hosts []Host) {
	sort.Slice(hosts, func(i, j int) bool {
		a, b := strings.ToLower(hosts[i].Metadata.Name), strings.ToLower(hosts[j].Metadata.Name)
		if a != b {
			return a < b
		}
		return hosts[i].Metadata.ID < hosts[j].Metadata.ID
	})
}
