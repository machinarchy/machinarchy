package resource

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestHostFactsValidate(t *testing.T) {
	now := time.Now()
	valid := func() HostFacts {
		return HostFacts{WorkspaceID: 1, HostID: "00000000-0000-4000-8000-000000000001", CollectedAt: now,
			OSPlatform: "linux", Architecture: "arm64", LogicalCPUs: 4}
	}
	if err := valid().Validate(now); err != nil {
		t.Fatalf("minimal facts: %v", err)
	}
	for name, change := range map[string]func(*HostFacts){
		"no workspace":     func(f *HostFacts) { f.WorkspaceID = 0 },
		"no host":          func(f *HostFacts) { f.HostID = "" },
		"no time":          func(f *HostFacts) { f.CollectedAt = time.Time{} },
		"future time":      func(f *HostFacts) { f.CollectedAt = now.Add(MaxFactClockSkew + time.Second) },
		"no platform":      func(f *HostFacts) { f.OSPlatform = "" },
		"no architecture":  func(f *HostFacts) { f.Architecture = "" },
		"long string":      func(f *HostFacts) { f.Kernel = strings.Repeat("a", maxFactLength+1) },
		"NUL byte":         func(f *HostFacts) { f.OSName = "a\x00b" },
		"escape sequence":  func(f *HostFacts) { f.OSVersion = "\x1b[31m" },
		"invalid UTF-8":    func(f *HostFacts) { f.OSName = "\xff" },
		"no CPUs":          func(f *HostFacts) { f.LogicalCPUs = 0 },
		"too many CPUs":    func(f *HostFacts) { f.LogicalCPUs = maxFactCPUs + 1 },
		"huge capacity":    func(f *HostFacts) { f.Memory = &Capacity{TotalBytes: math.MaxUint64} },
		"more than exists": func(f *HostFacts) { f.RootFS = &Capacity{TotalBytes: 1, AvailableBytes: 2} },
	} {
		facts := valid()
		change(&facts)
		if err := facts.Validate(now); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: Validate() = %v, want ErrInvalidResource", name, err)
		}
	}
}
