package resource

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

func TestHostPackagesBounds(t *testing.T) {
	t.Parallel()
	now := time.Now()
	valid := func() HostPackages {
		return HostPackages{WorkspaceID: 1, HostID: "00000000-0000-4000-8000-000000000001", CollectedAt: now,
			Manager: "dpkg", Packages: []HostPackage{{Name: "libstdc++6", Version: "1:14.2.0-1~deb13", Architecture: "amd64"}}}
	}
	if err := valid().Validate(now); err != nil {
		t.Fatal(err)
	}
	long := func(n int) string { return strings.Repeat("a", n+1) }
	for name, change := range map[string]func(*HostPackages){
		"no workspace":      func(p *HostPackages) { p.WorkspaceID = 0 },
		"no time":           func(p *HostPackages) { p.CollectedAt = time.Time{} },
		"future":            func(p *HostPackages) { p.CollectedAt = now.Add(time.Hour) },
		"manager":           func(p *HostPackages) { p.Manager = "brew" },
		"empty":             func(p *HostPackages) { p.Packages = nil },
		"empty truncated":   func(p *HostPackages) { p.Packages, p.Truncated = nil, true },
		"too many":          func(p *HostPackages) { p.Packages = slices.Repeat(p.Packages, agentv1.MaxPackages+1) },
		"no name":           func(p *HostPackages) { p.Packages[0].Name = "" },
		"no version":        func(p *HostPackages) { p.Packages[0].Version = "" },
		"long name":         func(p *HostPackages) { p.Packages[0].Name = long(agentv1.MaxPackageName) },
		"long version":      func(p *HostPackages) { p.Packages[0].Version = long(agentv1.MaxPackageVersion) },
		"long architecture": func(p *HostPackages) { p.Packages[0].Architecture = long(agentv1.MaxPackageArchitecture) },
		"control":           func(p *HostPackages) { p.Packages[0].Name = "a\x1b[2J" },
		"not utf-8":         func(p *HostPackages) { p.Packages[0].Version = "\xff" },
	} {
		p := valid()
		change(&p)
		if err := p.Validate(now); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHostPackagesNormalize(t *testing.T) {
	t.Parallel()
	a := HostPackage{Name: "a", Version: "1"}
	b := HostPackage{Name: "b", Version: "1", Architecture: "amd64"}
	p := HostPackages{Packages: []HostPackage{b, a, b}}
	p.Normalize()
	if !slices.Equal(p.Packages, []HostPackage{a, b}) {
		t.Fatalf("packages = %v", p.Packages)
	}
}
