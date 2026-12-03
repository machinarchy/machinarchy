package resource

import (
	"reflect"
	"testing"
	"time"
)

func TestHostFactsFingerprint(t *testing.T) {
	base := func() HostFacts {
		return HostFacts{CollectedAt: time.Unix(1_800_000_000, 0), OSPlatform: "linux", Architecture: "amd64", LogicalCPUs: 2,
			Memory: &Capacity{TotalBytes: 100, AvailableBytes: 50}, RootFS: &Capacity{TotalBytes: 200, AvailableBytes: 60},
			Disks:      []Disk{{Mount: "/a", TotalBytes: 1, AvailableBytes: 1}, {Mount: "/b", TotalBytes: 2}},
			Interfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"10.0.0.2/24", "10.0.0.1/24"}}, {Name: "eth1"}}}
	}
	fingerprint := func(f HostFacts) string {
		t.Helper()
		got, err := f.Fingerprint()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := fingerprint(base())

	same := base()
	same.CollectedAt = same.CollectedAt.Add(time.Hour)
	same.Memory.AvailableBytes, same.RootFS.AvailableBytes, same.Disks[0].AvailableBytes = 1, 2, 0
	same.Disks[0], same.Disks[1] = same.Disks[1], same.Disks[0]
	same.Interfaces[0], same.Interfaces[1] = same.Interfaces[1], same.Interfaces[0]
	same.Interfaces[1].Addresses = []string{"10.0.0.1/24", "10.0.0.2/24"}
	if fingerprint(same) != want {
		t.Error("time, available bytes or order changed the fingerprint")
	}

	for name, change := range map[string]func(*HostFacts){
		"kernel":       func(f *HostFacts) { f.Kernel = "6.13" },
		"memory total": func(f *HostFacts) { f.Memory.TotalBytes++ },
		"memory gone":  func(f *HostFacts) { f.Memory = nil },
		"disk total":   func(f *HostFacts) { f.Disks[1].TotalBytes++ },
		"address":      func(f *HostFacts) { f.Interfaces[0].Addresses[0] = "10.0.0.3/24" },
		"link":         func(f *HostFacts) { f.Interfaces[0].Up = true },
	} {
		changed := base()
		change(&changed)
		if fingerprint(changed) == want {
			t.Errorf("%s did not change the fingerprint", name)
		}
	}

	original := base()
	fingerprint(original)
	if !reflect.DeepEqual(original, base()) {
		t.Errorf("fingerprinting changed the facts: %+v", original)
	}
}
