package resource

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func targetHost(t *testing.T, name string, environment int, labels map[string]string) Host {
	t.Helper()
	host, err := NewHost(1, environment, name, labels, HostSpec{AccessTarget: HostAccessTarget{Endpoint: name + ":22"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return *host
}

func inventory(t *testing.T) []Host {
	return []Host{
		targetHost(t, "web-01", 1, map[string]string{"role": "web"}),
		targetHost(t, "web-02", 1, map[string]string{"role": "web", "canary": "true"}),
		targetHost(t, "DB-01", 1, map[string]string{"role": "db"}),
		targetHost(t, "cache-01", 0, map[string]string{"role": "cache"}),
	}
}

func names(hosts []Host) string {
	out := make([]string, len(hosts))
	for i, host := range hosts {
		out[i] = host.Metadata.Name
	}
	return strings.Join(out, ",")
}

// TestResolveHostTargets ports the legacy target-rule semantics to managed
// Hosts: selector, include and exclude by ID or name, all, built-in fields.
func TestResolveHostTargets(t *testing.T) {
	hosts := inventory(t)
	environments := map[int]string{1: "production"}
	tests := []struct {
		name     string
		rule     domain.TargetRule
		matched  string
		excluded string
	}{
		{"selector", domain.TargetRule{Selector: "role=web"}, "web-01,web-02", ""},
		{"exclude by name ignores case", domain.TargetRule{Selector: "role=web", Exclude: []string{"WEB-02"}}, "web-01", "web-02"},
		{"label absence", domain.TargetRule{Selector: "role=web,!canary"}, "web-01", ""},
		{"include adds", domain.TargetRule{Selector: "role=web", Include: []string{"db-01"}}, "DB-01,web-01,web-02", ""},
		{"include by ID", domain.TargetRule{Include: []string{string(hosts[3].Metadata.ID)}}, "cache-01", ""},
		{"exclude beats include", domain.TargetRule{Include: []string{"db-01", "web-01"}, Exclude: []string{"db-01"}}, "web-01", "DB-01"},
		{"all", domain.TargetRule{All: true}, "cache-01,DB-01,web-01,web-02", ""},
		{"environment field", domain.TargetRule{Selector: "environment=PRODUCTION,role in (db,cache)"}, "DB-01", ""},
		{"no environment", domain.TargetRule{Selector: "!environment"}, "cache-01", ""},
		{"name glob ignores case", domain.TargetRule{Selector: "name=db-*"}, "DB-01", ""},
		{"label values are case-sensitive", domain.TargetRule{Selector: "role=WEB"}, "", ""},
		{"phase field", domain.TargetRule{Selector: "phase=pending,role=cache"}, "cache-01", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			set, err := ResolveHostTargets(tc.rule, hosts, environments, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := names(set.Matched); got != tc.matched {
				t.Errorf("matched = %q, want %q", got, tc.matched)
			}
			if got := names(set.Excluded); got != tc.excluded {
				t.Errorf("excluded = %q, want %q", got, tc.excluded)
			}
		})
	}
}

func TestResolveHostTargetsReportsUnknownEntriesAndRejectsEmptyRules(t *testing.T) {
	set, err := ResolveHostTargets(domain.TargetRule{Selector: "role=web", Include: []string{"ghost"}, Exclude: []string{"ghost-2"}}, inventory(t), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(set.UnknownIncludes, ",") != "ghost" || strings.Join(set.UnknownExcludes, ",") != "ghost-2" {
		t.Fatalf("unknown = %v / %v", set.UnknownIncludes, set.UnknownExcludes)
	}
	for _, rule := range []domain.TargetRule{{}, {Exclude: []string{"web-01"}}, {All: true, Selector: "a"}} {
		if _, err := ResolveHostTargets(rule, inventory(t), nil, nil, nil); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("rule %+v: err = %v, want ErrInvalidInput", rule, err)
		}
	}
}

func TestHostTargetsHashTracksIDsAndGenerations(t *testing.T) {
	hosts := inventory(t)
	reversed := []Host{hosts[3], hosts[2], hosts[1], hosts[0]}
	if HostTargetsHash(hosts) != HostTargetsHash(reversed) {
		t.Fatal("hash must not depend on order")
	}
	bumped := append([]Host(nil), hosts...)
	bumped[0].Metadata.Generation++
	if HostTargetsHash(hosts) == HostTargetsHash(bumped) {
		t.Fatal("hash must change when a host's generation changes")
	}
}

func TestResolveHostTargetsByFacts(t *testing.T) {
	hosts := inventory(t)
	environments := map[int]string{1: "production"}
	byName := map[string]ID{}
	for _, host := range hosts {
		byName[host.Metadata.Name] = host.Metadata.ID
	}
	// DB-01 and cache-01 reported nothing; web-02 reported no kernel.
	facts := map[ID]*HostFacts{
		byName["web-01"]: {OSPlatform: "linux", OSName: "Debian GNU/Linux", OSVersion: "13", Kernel: "6.12", Architecture: "amd64", LogicalCPUs: 8,
			Custom: map[string]string{"role": "Web", "build": "1.2+3~rc1", "rack.id": "r1"}},
		byName["web-02"]: {OSPlatform: "darwin", Architecture: "arm64", LogicalCPUs: 4, Custom: map[string]string{"role": "db"}},
	}
	for selector, want := range map[string]string{
		"facts.os=LINUX":                "web-01",
		"facts.os_name=debian*":         "web-01",
		"facts.os_version=13":           "web-01",
		"facts.arch in (arm64,riscv64)": "web-02",
		"facts.cpus=4":                  "web-02",
		"facts.kernel":                  "web-01",
		"facts.os,role=web":             "web-01,web-02",
		// Unknown values never satisfy a negative comparison.
		"facts.os!=linux":                   "web-02",
		"facts.os notin (windows)":          "web-01,web-02",
		"facts.kernel!=5.*":                 "web-01",
		"facts.os_name!=x,facts.os=darwin":  "",
		"!facts.os":                         "cache-01,DB-01",
		"!facts.kernel,role in (web,cache)": "cache-01,web-02",
		// Custom facts: keys exact, values ignore case, unknown stays unknown.
		"facts.custom.role=web":           "web-01",
		"facts.custom.build=1.2+3~rc1":    "web-01",
		"facts.custom.rack.id":            "web-01",
		"facts.custom.role!=web":          "web-02",
		"facts.custom.rack.id!=r2":        "web-01",
		"facts.custom.rack.id notin (r2)": "web-01",
		"!facts.custom.rack.id":           "cache-01,DB-01,web-02",
	} {
		set, err := ResolveHostTargets(domain.TargetRule{Selector: selector}, hosts, environments, facts, nil)
		if err != nil {
			t.Fatalf("%s: %v", selector, err)
		}
		if got := names(set.Matched); got != want {
			t.Errorf("%s: matched = %q, want %q", selector, got, want)
		}
	}
	for _, selector := range []string{"facts.oss=linux", "!facts.", "facts.Os", "facts.custom", "!facts.custom.Role", "facts.custom.a/b=1", "!facts.custom.a..b/"} {
		if _, err := ResolveHostTargets(domain.TargetRule{Selector: selector}, hosts, environments, facts, nil); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", selector, err)
		}
	}
}

func TestResolveHostTargetsByPackages(t *testing.T) {
	hosts := inventory(t)
	byName := map[string]ID{}
	for _, host := range hosts {
		byName[host.Metadata.Name] = host.Metadata.ID
	}
	// web-01 is complete, web-02 truncated, DB-01 complete without any of the
	// names, cache-01 has no inventory.
	packages := map[ID]*PackageSelection{
		byName["web-01"]: {Installed: map[string][]string{"nginx": {"1.24.0-2", "1:1.26+b~1"}, "libc6": {"2.36"}}},
		byName["web-02"]: {Truncated: true, Installed: map[string][]string{"nginx": {"1.18.0"}}},
		byName["DB-01"]:  {Installed: map[string][]string{}},
	}
	for selector, want := range map[string]string{
		"facts.package.nginx":                      "web-01,web-02",
		"facts.package.nginx=1.18*":                "web-02",
		"facts.package.nginx=1:1.26+B~1":           "web-01",
		"facts.package.nginx in (1.24*,9*)":        "web-01",
		"facts.package.Nginx":                      "",
		"facts.package.nginx!=1.18*":               "web-01",
		"facts.package.nginx!=1.24*":               "", // one version matches; web-02 is truncated
		"facts.package.nginx notin (9*)":           "web-01",
		"facts.package.libc6!=9":                   "web-01",
		"!facts.package.nginx":                     "DB-01",
		"!facts.package.libc6":                     "DB-01", // never the truncated or the unknown
		"!facts.package.nginx,role in (web,cache)": "",
		"facts.package.nginx,!facts.package.libc6": "",
	} {
		set, err := ResolveHostTargets(domain.TargetRule{Selector: selector}, hosts, nil, nil, packages)
		if err != nil {
			t.Fatalf("%s: %v", selector, err)
		}
		if got := names(set.Matched); got != want {
			t.Errorf("%s: matched = %q, want %q", selector, got, want)
		}
	}
	for _, selector := range []string{"facts.package", "facts.package.", "!facts.package.", "facts.package.g++", "facts.packages.nginx",
		"facts.package." + strings.Repeat("a", 50)} {
		if _, err := ResolveHostTargets(domain.TargetRule{Selector: selector}, hosts, nil, nil, packages); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", selector, err)
		}
	}
	// A subject whose packages cannot be read matches no package requirement.
	for _, expr := range []string{"!facts.package.nginx", "facts.package.nginx!=1"} {
		selector, err := domain.ParseSelector(expr)
		if err != nil {
			t.Fatal(err)
		}
		if selector.MatchesFields(hosts[0].SelectorField("", nil)) {
			t.Errorf("%s matched without package information", expr)
		}
	}
}

// Labels that selectors would read as facts cannot be added, while a Host that
// already has one stays writable.
func TestFactLabelKeysAreReserved(t *testing.T) {
	now := time.Now()
	if _, err := NewHost(1, 0, "a", map[string]string{"facts.os": "linux"}, HostSpec{}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("new Host = %v", err)
	}
	host, err := NewHost(1, 0, "a", map[string]string{"factsheet": "x"}, HostSpec{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.UpdateMetadata(host.Metadata.Revision, "a", 0, map[string]string{"facts.x": "y"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("add = %v", err)
	}
	host.Metadata.Labels = map[string]string{"facts.old": "y"}
	if err := host.Validate(); err != nil {
		t.Fatalf("existing label: %v", err)
	}
	if err := host.UpdateMetadata(host.Metadata.Revision, "b", 0, map[string]string{"facts.old": "y"}, now); err != nil {
		t.Fatalf("keep: %v", err)
	}
	if err := host.UpdateMetadata(host.Metadata.Revision, "b", 0, nil, now); err != nil {
		t.Fatalf("remove: %v", err)
	}
}

func TestResolveHostTargetsWithGroups(t *testing.T) {
	hosts := inventory(t)
	parse := func(expression string) *domain.Selector {
		selector, err := domain.ParseSelector(expression)
		if err != nil {
			t.Fatal(err)
		}
		return selector
	}
	members := []*domain.Selector{parse("role=web"), parse("role=db")}
	for name, tc := range map[string]struct {
		rule     domain.TargetRule
		members  []*domain.Selector
		matched  string
		excluded string
	}{
		"union":                {rule: domain.TargetRule{}, members: members, matched: "DB-01,web-01,web-02"},
		"order has no effect":  {rule: domain.TargetRule{}, members: []*domain.Selector{members[1], members[0]}, matched: "DB-01,web-01,web-02"},
		"selector narrows":     {rule: domain.TargetRule{Selector: "canary"}, members: members, matched: "web-02"},
		"include then exclude": {rule: domain.TargetRule{Selector: "canary", Include: []string{"cache-01", "db-01"}, Exclude: []string{"db-01"}}, members: members, matched: "cache-01,web-02", excluded: "DB-01"},
		"no member selector":   {rule: domain.TargetRule{Selector: "role"}},
	} {
		tc.rule.Groups = []string{"g"}
		set, err := ResolveHostTargets(tc.rule, hosts, nil, nil, nil, tc.members...)
		if err != nil || names(set.Matched) != tc.matched || names(set.Excluded) != tc.excluded || len(set.Groups) != 1 {
			t.Errorf("%s: %s / %s, %v", name, names(set.Matched), names(set.Excluded), err)
		}
	}
	// Without groups nothing changes and nothing is echoed.
	set, err := ResolveHostTargets(domain.TargetRule{Selector: "role=db"}, hosts, nil, nil, nil, members...)
	if err != nil || names(set.Matched) != "DB-01" || set.Groups != nil {
		t.Fatalf("rule without groups = %+v, %v", set, err)
	}
	for name, rule := range map[string]domain.TargetRule{
		"with all":     {All: true, Groups: []string{"g"}},
		"blank entry":  {Groups: []string{" "}},
		"too many":     {Groups: make([]string, domain.MaxRuleGroups+1)},
		"exclude only": {Exclude: []string{"web-01"}, Groups: []string{}},
	} {
		if err := rule.Validate(); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s error = %v", name, err)
		}
	}
}
