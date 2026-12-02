package resource

import (
	"errors"
	"math"
	"slices"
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
	full := valid()
	full.Disks = slices.Repeat([]Disk{{Mount: "/", TotalBytes: 2, AvailableBytes: 1}}, maxFactDisks)
	full.Interfaces = slices.Repeat([]NetworkInterface{{Name: "eth0",
		Addresses: slices.Repeat([]string{"10.0.0.1/24"}, maxFactAddresses)}}, maxFactInterfaces)
	if err := full.Validate(now); err != nil {
		t.Fatalf("facts at the bounds: %v", err)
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
		"too many disks":   func(f *HostFacts) { f.Disks = slices.Repeat([]Disk{{Mount: "/"}}, maxFactDisks+1) },
		"disk no mount":    func(f *HostFacts) { f.Disks = []Disk{{Device: "/dev/sda1"}} },
		"disk escape":      func(f *HostFacts) { f.Disks = []Disk{{Mount: "/\x1b[31m"}} },
		"long device":      func(f *HostFacts) { f.Disks = []Disk{{Mount: "/", Device: strings.Repeat("a", maxFactLength+1)}} },
		"disk overfull":    func(f *HostFacts) { f.Disks = []Disk{{Mount: "/", TotalBytes: 1, AvailableBytes: 2}} },
		"disk huge":        func(f *HostFacts) { f.Disks = []Disk{{Mount: "/", TotalBytes: math.MaxUint64}} },
		"too many interfaces": func(f *HostFacts) {
			f.Interfaces = slices.Repeat([]NetworkInterface{{Name: "eth0"}}, maxFactInterfaces+1)
		},
		"too many addresses": func(f *HostFacts) {
			f.Interfaces = []NetworkInterface{{Name: "eth0", Addresses: slices.Repeat([]string{"10.0.0.1/24"}, maxFactAddresses+1)}}
		},
		"interface no name": func(f *HostFacts) { f.Interfaces = []NetworkInterface{{Up: true}} },
		"address newline":   func(f *HostFacts) { f.Interfaces = []NetworkInterface{{Name: "eth0", Addresses: []string{"a\nb"}}} },
		"MAC escape":        func(f *HostFacts) { f.Interfaces = []NetworkInterface{{Name: "eth0", MAC: "\x1b"}} },
	} {
		facts := valid()
		change(&facts)
		if err := facts.Validate(now); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: Validate() = %v, want ErrInvalidResource", name, err)
		}
	}
}
