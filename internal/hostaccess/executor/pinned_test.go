package executor

import (
	"regexp"
	"strings"
	"testing"
)

func TestPinnedVersionIsTheOneOfTheChecksums(t *testing.T) {
	version := PinnedVersion()
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(version) || !strings.Contains(pins, "_v"+version+"_linux_amd64") {
		t.Fatalf("PinnedVersion = %q for %q", version, pins)
	}
}
